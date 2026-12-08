package node

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"

	"github.com/echofog/echofog-core/internal/network/exit_gateway"
	"github.com/echofog/echofog-core/internal/protection/core/identity"
	"github.com/echofog/echofog-core/internal/wallet/tonwallet"
)

// initTonWallet binds the built-in TON wallet to the identity's wallet key. The address is
// derived offline; liteservers are contacted on first balance or transfer request.
func (n *Node) initTonWallet() {
	net := tonwallet.Network(n.Cfg.Ton.Network)
	if env := os.Getenv("ECHOFOG_TON_NETWORK"); env != "" {
		net = tonwallet.Network(env)
	}
	if net == "" {
		net = tonwallet.Mainnet
	}
	cacheDir := ""
	if n.Cfg.Storage.DatabasePath != "" {
		cacheDir = filepath.Join(filepath.Dir(n.Cfg.Storage.DatabasePath), "ton")
	}
	// The TON key comes from the standard 24-word TON phrase, which is itself derived from the
	// EchoFog wallet key: one backup restores both, and the phrase imports into TON wallets.
	phrase, err := tonwallet.DeriveRecoveryPhrase(n.identity)
	if err != nil {
		n.Logger.Warn("TON wallet unavailable", "err", err)
		return
	}
	signer, err := tonwallet.NewPhraseSigner(phrase)
	// Drop the references to the word list so this slice does not keep the chosen ordering reachable
	// any longer than needed. The words are public BIP-39 entries and cannot be zeroed (they are
	// shared constants); the actual TON key now lives sealed in the signer's enclave, and the
	// secret-derived bytes behind the word choice were wiped inside DeriveRecoveryPhrase.
	for i := range phrase {
		phrase[i] = ""
	}
	if err != nil {
		n.Logger.Warn("TON wallet unavailable", "err", err)
		return
	}
	w, err := tonwallet.New(signer, net, cacheDir)
	if err != nil {
		n.Logger.Warn("TON wallet unavailable", "err", err)
		return
	}
	n.TonWallet = w

	supportAddr := n.Cfg.Payments.SupportAddress
	if supportAddr != "" {
		// a typo here would send every tip into the void: refuse an address that does not parse
		// for this network
		if _, err := w.ParseRecipient(supportAddr); err != nil {
			n.Logger.Warn("support address ignored, it is not a valid TON address for this network", "err", err)
			supportAddr = ""
		}
	}
	n.Support = tonwallet.LoadSupport(cacheDir, supportAddr)
	n.Logger.Info("TON wallet ready", "network", net, "address", w.Address())

	// Vouchers signed to this node and not cashed yet are money: keep cashing them even when the
	// exit is not shared any more. Protocol 2 keeps the v1 network off, and cashing goes to the
	// TON network, so the book waits for the v2 stack.
	if n.NetworkOff() {
		return
	}
	if p := n.exitVoucherPath(); p != "" {
		if _, err := os.Stat(p); err == nil {
			n.exitLedgerMu.Lock()
			n.openExitVouchersLocked()
			n.exitLedgerMu.Unlock()
		}
	}
}

func (n *Node) exitVoucherPath() string {
	if n.Cfg.Storage.DatabasePath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(n.Cfg.Storage.DatabasePath), "ton", "exit-vouchers.json")
}

// openExitVouchersLocked opens the voucher book once and starts saving it and cashing what it
// holds for as long as the node runs.
func (n *Node) openExitVouchersLocked() *exit_gateway.VoucherBook {
	if n.exitVouchers == nil && n.TonWallet != nil {
		w := n.TonWallet
		n.exitVouchers = exit_gateway.NewVoucherBook(n.exitVoucherPath(), w.GlobalID(), w.WalletAddress(), w)
		n.exitVouchers.Start(n.Ctx)
		go n.exitVouchers.RunClaims(n.Ctx, exit_gateway.DefaultClaimPolicy())
	}
	return n.exitVouchers
}

// ExitVouchers returns the voucher book once it is open.
func (n *Node) ExitVouchers() *exit_gateway.VoucherBook {
	n.exitLedgerMu.Lock()
	defer n.exitLedgerMu.Unlock()
	return n.exitVouchers
}

// ErrWrongPassword is returned when a sensitive export is attempted with a bad app password.
var ErrWrongPassword = errors.New("wrong password")

// TonRecoveryPhrase re-checks the app password, then returns the 24-word TON phrase for export
// into another TON wallet.
func (n *Node) TonRecoveryPhrase(appPassword []byte) ([]string, error) {
	if n.identity == nil {
		return nil, errors.New("log in first")
	}
	done, err := n.useProfile()
	if err != nil {
		return nil, err
	}
	defer done()
	probe := identity.NewProtectedIdentity(profileStore{n})
	if err := passwordError(probe.Load(appPassword)); err != nil {
		return nil, err
	}
	return tonwallet.DeriveRecoveryPhrase(n.identity)
}

// EnableExitPayments lets this node's exit take USDT for traffic: it opens the ledger (kept next to
// the database) and tells the exit which wallet clients pay into. Safe to call repeatedly.
func (n *Node) EnableExitPayments() error {
	if n.TonWallet == nil {
		return errors.New("the TON wallet is not available, log in first")
	}
	if n.ExitService == nil {
		return errors.New("node is not running")
	}
	n.exitLedgerMu.Lock()
	defer n.exitLedgerMu.Unlock()
	if n.exitLedger == nil {
		path := ""
		if n.Cfg.Storage.DatabasePath != "" {
			path = filepath.Join(filepath.Dir(n.Cfg.Storage.DatabasePath), "ton", "exit-ledger.json")
		}
		n.exitLedger = exit_gateway.NewLedger(path)
		n.exitLedger.Start()
	}
	if key, err := payTagKey(n.identity); err == nil {
		n.ExitService.SetPayTagKey(key)
	} else {
		n.Logger.Warn("exit pay tags stay unkeyed", "err", err)
	}
	n.ExitService.SetPayments(n.exitLedger, n.ID, n.TonWallet.Address())
	n.ExitService.SetVouchers(n.openExitVouchersLocked())
	return nil
}

// payTagKey is the secret the exit keys its clients' pay tags with: a hash of a signature by the
// wallet key over a fixed domain. ed25519 signs deterministically, so it is the same after every
// restart and on a restored device, and only the holder of the key can make it.
func payTagKey(s tonwallet.Signer) ([]byte, error) {
	if s == nil {
		return nil, errors.New("no identity")
	}
	sig, err := s.SignWalletTransaction([]byte("echofog/exit-pay-tag-key/v1"))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(sig)
	clear(sig)
	return sum[:], nil
}

// ExitLedger returns the ledger once payments are enabled.
func (n *Node) ExitLedger() *exit_gateway.Ledger {
	n.exitLedgerMu.Lock()
	defer n.exitLedgerMu.Unlock()
	return n.exitLedger
}

// closeExitLedger writes the ledger out when the node stops.
func (n *Node) closeExitLedger() {
	n.exitLedgerMu.Lock()
	l, v := n.exitLedger, n.exitVouchers
	n.exitLedgerMu.Unlock()
	if l != nil {
		l.Close()
	}
	if v != nil {
		_ = v.Flush()
	}
}
