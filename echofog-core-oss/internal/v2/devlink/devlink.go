// Package devlink links a new device to an account that another device already holds (link/1, MULTIDEVICE-2-LINK).
//
// The new device shows an invitation (QR): its device key, a one-time nonce of 128 bits, a key it made for this one use, and
// a term of two minutes. The main device takes the invitation in, answers with a key of its own, and both derive the same
// secret: each shows the same six digits. Only when the person confirms that they match on both screens does the main device
// seal the package (the account key, a copy of the account, the new device list) to that secret and put it on the channel.
// Nothing before the confirmation holds a secret, and no third party that sees the channel or the invitation can open it.
package devlink

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"sync"
	"time"

	"crypto/hkdf"
	"golang.org/x/crypto/chacha20poly1305"
)

const (
	// Term is how long an invitation lives.
	Term = 2 * time.Minute
	// GuestLife is how long the guest node of a new device lives at most: the term of the invitation, then as long again for the
	// package. After that (or at once when the package is taken) the host stops it and wipes its throwaway key.
	GuestLife = 2 * Term
	// Scheme starts an invitation string.
	Scheme = "echofog://link/1"

	nonceLen   = 16
	maxPackage = 32 << 20
	maxSeen    = 256
	// maxInviteText bounds the text of a QR: the guest link of a node is a few hundred bytes.
	maxInviteText = 8192
)

var (
	ErrInvite    = errors.New("devlink: not an invitation to link a device")
	ErrExpired   = errors.New("devlink: the invitation has expired")
	ErrReplay    = errors.New("devlink: this invitation was used already")
	ErrNoMatch   = errors.New("devlink: the codes were not confirmed")
	ErrPackage   = errors.New("devlink: the package cannot be opened")
	ErrOfferSeen = errors.New("devlink: an answer was taken already")
)

// Channel is a place both devices can put a blob under a name and fetch it from: a relay mailbox, a direct link, a LAN
// socket. Names are derived from the nonce, so a bystander learns nothing but that something is waiting.
type Channel interface {
	Put(name string, blob []byte) error
	Get(name string) ([]byte, bool, error)
}

// Package is what the main device hands over: the root of the account's key tree, 64 bytes (key and chain code; a desktop
// keeps exactly this, a phone derives it from its phrase), from which the new device makes an ordinary profile as a restore does, the copy of the account (app, ACCOUNT-EXPORT-1, in memory) and the device list that already
// holds the new device.
type Package struct {
	V    int    `json:"v"`
	Root []byte `json:"root"`
	Copy []byte `json:"copy,omitempty"`
	List []byte `json:"list"`
	// Card is the card of the main device (card.go): the new one answers with its own into the queue it names.
	Card []byte `json:"card,omitempty"`
}

// Invitation is what the new device shows.
type Invitation struct {
	Device []byte // the key of the new device (keys.AKey form)
	Eph    []byte // X25519 public key made for this one linking
	Nonce  [nonceLen]byte
	Expiry time.Time
	// GuestAccount and GuestIntro say where the main device writes to the new device before it has an account: the node ID of
	// its guest node and the link (chat LinkIntro) of that node. Both empty: the channel is given to Scan by other means.
	GuestAccount []byte
	GuestIntro   []byte
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// String is the text of the QR.
func (i Invitation) String() string {
	q := url.Values{}
	q.Set("d", b64(i.Device))
	q.Set("k", b64(i.Eph))
	q.Set("n", b64(i.Nonce[:]))
	q.Set("e", strconv.FormatInt(i.Expiry.Unix(), 10))
	if len(i.GuestIntro) > 0 {
		q.Set("a", b64(i.GuestAccount))
		q.Set("g", b64(i.GuestIntro))
	}
	return Scheme + "?" + q.Encode()
}

// ParseInvitation reads a QR text.
func ParseInvitation(s string) (Invitation, error) {
	var inv Invitation
	u, err := url.Parse(s)
	if err != nil || len(s) > maxInviteText || s[:min(len(s), len(Scheme))] != Scheme {
		return inv, ErrInvite
	}
	q := u.Query()
	dev, e1 := base64.RawURLEncoding.DecodeString(q.Get("d"))
	eph, e2 := base64.RawURLEncoding.DecodeString(q.Get("k"))
	n, e3 := base64.RawURLEncoding.DecodeString(q.Get("n"))
	exp, e4 := strconv.ParseInt(q.Get("e"), 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || len(n) != nonceLen || len(eph) != 32 || len(dev) == 0 || len(dev) > 64 {
		return inv, ErrInvite
	}
	if _, err := ecdh.X25519().NewPublicKey(eph); err != nil {
		return inv, ErrInvite
	}
	inv.Device, inv.Eph, inv.Expiry = dev, eph, time.Unix(exp, 0)
	if g := q.Get("g"); g != "" {
		acc, e1 := base64.RawURLEncoding.DecodeString(q.Get("a"))
		gi, e2 := base64.RawURLEncoding.DecodeString(g)
		if e1 != nil || e2 != nil || len(acc) != 32 || len(gi) == 0 {
			return Invitation{}, ErrInvite
		}
		inv.GuestAccount, inv.GuestIntro = acc, gi
	}
	copy(inv.Nonce[:], n)
	return inv, nil
}

func chanName(kind string, nonce [nonceLen]byte) string {
	h := sha256.Sum256(append([]byte("echofog/link/1/"+kind), nonce[:]...))
	return b64(h[:])
}

// session is the secret both sides derive: the code to compare and the key of the package.
type session struct {
	code string
	key  []byte
	aad  []byte
}

func derive(shared []byte, inv Invitation, ekp []byte) (*session, error) {
	ctx := append([]byte{}, inv.Nonce[:]...)
	ctx = append(ctx, inv.Eph...)
	ctx = append(ctx, ekp...)
	ctx = append(ctx, inv.Device...)
	var exp [8]byte
	binary.BigEndian.PutUint64(exp[:], uint64(inv.Expiry.Unix()))
	ctx = append(ctx, exp[:]...)
	prk := append(append([]byte{}, shared...), ctx...)
	codeBytes, err := hkdf.Key(sha256.New, prk, inv.Nonce[:], "echofog/link/1/code", 4)
	if err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, prk, inv.Nonce[:], "echofog/link/1/key", chacha20poly1305.KeySize)
	if err != nil {
		return nil, err
	}
	return &session{
		code: fmt.Sprintf("%06d", binary.BigEndian.Uint32(codeBytes)%1_000_000),
		key:  key,
		aad:  append([]byte("echofog/link/1/pkg"), ctx...),
	}, nil
}

func seal(s *session, p *Package) ([]byte, error) {
	plain, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	defer clear(plain) // it holds the root of the account's key tree
	aead, err := chacha20poly1305.NewX(s.key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plain, s.aad), nil
}

func open(s *session, blob []byte) (*Package, error) {
	aead, err := chacha20poly1305.NewX(s.key)
	if err != nil || len(blob) < aead.NonceSize()+aead.Overhead() || len(blob) > maxPackage {
		return nil, ErrPackage
	}
	plain, err := aead.Open(nil, blob[:aead.NonceSize()], blob[aead.NonceSize():], s.aad)
	if err != nil {
		return nil, ErrPackage
	}
	var p Package
	if json.Unmarshal(plain, &p) != nil || p.V != 1 {
		return nil, ErrPackage
	}
	return &p, nil
}

// ---- the new device ----

// Pending is the new device while it waits.
type Pending struct {
	inv  Invitation
	priv *ecdh.PrivateKey

	mu     sync.Mutex
	sess   *session
	state  int // 0 waiting for an answer, 1 code shown, 2 matched, 3 done or refused
	refuse bool
}

// Begin makes the invitation of the new device, whose key is device.
func Begin(device []byte, now time.Time) (*Pending, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	p := &Pending{priv: priv}
	p.inv = Invitation{Device: append([]byte(nil), device...), Eph: priv.PublicKey().Bytes(), Expiry: now.Add(Term)}
	if _, err := rand.Read(p.inv.Nonce[:]); err != nil {
		return nil, err
	}
	return p, nil
}

// Invitation is what to show.
func (p *Pending) Invitation() Invitation { return p.inv }

// Code is the six digits once an answer came in ("" before that).
func (p *Pending) Code() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sess == nil {
		return ""
	}
	return p.sess.code
}

// Poll looks for the answer of the main device. It takes the first answer only; a second one is not looked at. It returns
// the code to show when an answer is taken.
func (p *Pending) Poll(ch Channel, now time.Time) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if now.After(p.inv.Expiry) {
		return "", ErrExpired
	}
	if p.sess != nil {
		return p.sess.code, nil
	}
	blob, ok, err := ch.Get(chanName("offer", p.inv.Nonce))
	if err != nil || !ok {
		return "", err
	}
	pub, err := ecdh.X25519().NewPublicKey(blob)
	if err != nil {
		return "", ErrPackage
	}
	shared, err := p.priv.ECDH(pub)
	if err != nil {
		return "", ErrPackage
	}
	s, err := derive(shared, p.inv, blob)
	if err != nil {
		return "", err
	}
	p.sess, p.state = s, 1
	return s.code, nil
}

// Matched records the answer of the person: the codes are the same on both screens, or not. A refusal ends the linking for good.
func (p *Pending) Matched(yes bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sess == nil || p.state != 1 {
		return
	}
	if yes {
		p.state = 2
	} else {
		p.state, p.refuse = 3, true
	}
}

// Receive fetches the package. It is opened only after the person said the codes match, and only once.
func (p *Pending) Receive(ch Channel, now time.Time) (*Package, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if now.After(p.inv.Expiry.Add(Term)) { // the term is for the answer; the package may take a little longer
		return nil, false, ErrExpired
	}
	if p.refuse || p.state != 2 {
		return nil, false, ErrNoMatch
	}
	blob, ok, err := ch.Get(chanName("pkg", p.inv.Nonce))
	if err != nil || !ok {
		return nil, false, err
	}
	pk, err := open(p.sess, blob)
	if err != nil {
		return nil, false, err
	}
	p.state = 3
	return pk, true, nil
}

// ---- the main device ----

// Registry remembers the nonces a main device took in, so that an invitation works once.
type Registry struct {
	mu   sync.Mutex
	seen map[[nonceLen]byte]time.Time
}

// Approval is the main device between taking the invitation in and sending the package.
type Approval struct {
	inv  Invitation
	sess *session
	ekp  []byte
	sent bool
	mu   sync.Mutex
}

// Scan takes an invitation in, checks its term, burns its nonce and answers on the channel. The code to compare is Approval.Code.
func (r *Registry) Scan(text string, ch Channel, now time.Time) (*Approval, error) {
	inv, err := ParseInvitation(text)
	if err != nil {
		return nil, err
	}
	if now.After(inv.Expiry) || inv.Expiry.After(now.Add(Term+10*time.Second)) {
		return nil, ErrExpired
	}
	r.mu.Lock()
	if r.seen == nil {
		r.seen = map[[nonceLen]byte]time.Time{}
	}
	if _, dup := r.seen[inv.Nonce]; dup {
		r.mu.Unlock()
		return nil, ErrReplay
	}
	if len(r.seen) >= maxSeen {
		for k, t := range r.seen {
			if now.After(t) {
				delete(r.seen, k)
			}
		}
	}
	r.seen[inv.Nonce] = inv.Expiry.Add(Term)
	r.mu.Unlock()

	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	pub, err := ecdh.X25519().NewPublicKey(inv.Eph)
	if err != nil {
		return nil, ErrInvite
	}
	shared, err := priv.ECDH(pub)
	if err != nil {
		return nil, ErrInvite
	}
	ekp := priv.PublicKey().Bytes()
	s, err := derive(shared, inv, ekp)
	if err != nil {
		return nil, err
	}
	if err := ch.Put(chanName("offer", inv.Nonce), ekp); err != nil {
		return nil, err
	}
	return &Approval{inv: inv, sess: s, ekp: ekp}, nil
}

// Code is the six digits to compare with the new device's screen.
func (a *Approval) Code() string { return a.sess.code }

// Device is the key of the device being linked.
func (a *Approval) Device() []byte { return a.inv.Device }

// Send seals the package and puts it on the channel. confirmed is the answer of the person to "the code matches?"; without
// a yes nothing is sent. The package goes once.
func (a *Approval) Send(ch Channel, p *Package, confirmed bool, now time.Time) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !confirmed {
		return ErrNoMatch
	}
	if now.After(a.inv.Expiry.Add(Term)) {
		return ErrExpired
	}
	if a.sent {
		return ErrReplay
	}
	p.V = 1
	blob, err := seal(a.sess, p)
	if err != nil {
		return err
	}
	if err := ch.Put(chanName("pkg", a.inv.Nonce), blob); err != nil {
		return err
	}
	a.sent = true
	return nil
}

// SetGuest names the guest node of the new device in the invitation (before it is shown): the main device writes to it.
func (p *Pending) SetGuest(account, intro []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.inv.GuestAccount = append([]byte(nil), account...)
	p.inv.GuestIntro = append([]byte(nil), intro...)
}
