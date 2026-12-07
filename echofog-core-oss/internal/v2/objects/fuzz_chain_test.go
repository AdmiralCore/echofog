package objects

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/keys"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"google.golang.org/protobuf/proto"
)

// chainFrom makes a device list as the script says, signed as it should be wherever the script does not spoil it: the
// signatures hold, so what is fuzzed is what comes after them.
func chainFrom(t testing.TB, account *keys.Signer, devs []*keys.Signer, script []byte) []byte {
	next := func() int {
		if len(script) == 0 {
			return 0
		}
		b := script[0]
		script = script[1:]
		return int(b)
	}
	by := devs[next()%len(devs)]
	primary := next() % len(devs)
	body := &pb.DeviceList{By: by.Public()}
	for i := range 1 + next()%len(devs) {
		d := &pb.Device{Key: devs[i].Public(), Lane: uint32(i + 1), AddedSeq: 1}
		if i == primary {
			d.Flags = DevicePrimary
		}
		body.Devices = append(body.Devices, d)
	}
	for i, mask := 0, next(); i < len(devs); i++ {
		if mask&(1<<i) != 0 {
			body.Revoked = append(body.Revoked, devs[i].Public())
		}
	}
	var seq, takeover uint64
	for range next() % (MaxChain + 4) {
		kind, who, step := next(), next(), next()
		from, to := devs[who%len(devs)], devs[(who/len(devs))%len(devs)]
		seq += uint64(step % 4) // 0: out of order
		e := &pb.ChainEntry{Kind: uint32(kind % 4), Seq: seq, From: from.Public(), To: to.Public()}
		signer := from
		if e.Kind == ChainTakeover {
			signer, takeover = to, seq
		}
		e.Sig = signer.Sign(ChainSignedBytes(account.Public().ID(), e))
		if kind >= 250 {
			e.Sig[0] ^= 1
		}
		body.Chain = append(body.Chain, e)
	}
	body.ResetSeq = takeover
	if next()%8 == 7 {
		body.ResetSeq = takeover + 1
	}
	listSeq := seq + uint64(next()%3)
	if listSeq == 0 {
		listSeq = 1
	}
	msg, err := DeviceListByBytes(account.Public().ID(), listSeq, fixedTime+hour, body)
	if err != nil {
		t.Fatal(err)
	}
	body.BySig = by.Sign(msg)
	raw, err := Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	env, err := Seal(LabelDevices, account, listSeq, fixedTime+hour, raw)
	if err != nil {
		return nil // too long for a list
	}
	return env
}

// held are the rules every accepted list keeps.
func held(t *testing.T, dl *DeviceList) {
	t.Helper()
	chain := dl.Body.GetChain()
	if len(chain) > MaxChain || len(dl.Devices()) > maxDevices || len(dl.Revoked()) > maxRevoked {
		t.Fatalf("over a limit: %d chain, %d devices, %d removed", len(chain), len(dl.Devices()), len(dl.Revoked()))
	}
	if dl.By() == nil {
		return
	}
	var last, takeover uint64
	for _, e := range chain {
		if e.GetSeq() <= last || e.GetSeq() > dl.Env.Seq {
			t.Fatalf("a chain out of order was taken")
		}
		last = e.GetSeq()
		if e.GetKind() == ChainTakeover {
			takeover = e.GetSeq()
		}
	}
	if takeover != dl.ResetSeq() || dl.Primary() == nil {
		t.Fatalf("reset_seq %d, last takeover %d, primary %x", dl.ResetSeq(), takeover, dl.Primary())
	}
}

// FuzzDeviceChain: two lists of one account with their chains, revocations and takeovers. Neither reading one nor
// deciding whether it may follow the other panics, and what is accepted keeps the rules.
func FuzzDeviceChain(f *testing.F) {
	account := testSigner(f, "chain-account")
	devs := []*keys.Signer{testSigner(f, "chain-a"), testSigner(f, "chain-b"), testSigner(f, "chain-c")}
	one := []byte{0, 0, 2, 0, 0}
	handover := []byte{0, 1, 2, 0, 1, ChainHandover, 3, 1}
	takeover := []byte{2, 2, 2, 1, 1, ChainTakeover, 6, 2}
	long := append([]byte{0, 1, 2, 0, MaxChain + 1}, make([]byte, 3*(MaxChain+1))...)
	for i := 5; i+2 < len(long); i += 3 {
		long[i], long[i+1], long[i+2] = ChainHandover, 3, 1
	}
	for _, s := range [][]byte{one, handover, takeover} {
		if _, err := VerifyKeptDeviceList(chainFrom(f, account, devs, s)); err != nil {
			f.Fatalf("the seed %v is refused: %v", s, err)
		}
	}
	f.Add(one, handover)
	f.Add(one, takeover)
	f.Add(handover, long)
	f.Fuzz(func(t *testing.T, a, b []byte) {
		var have *DeviceList
		for _, script := range [][]byte{a, b} {
			dl, err := VerifyKeptDeviceList(chainFrom(t, account, devs, script))
			if err != nil {
				continue
			}
			held(t, dl)
			gone := map[string]bool{}
			if have != nil {
				for _, r := range have.Revoked() {
					gone[string(r)] = true
				}
				_ = dl.Newer(have)
			}
			_ = dl.Follows(have, gone)
			have = dl
		}
	})
}

// FuzzDeviceListBody: any body under the account's own signature.
func FuzzDeviceListBody(f *testing.F) {
	account := testSigner(f, "body-account")
	devs := []*keys.Signer{testSigner(f, "body-a"), testSigner(f, "body-b")}
	for _, s := range [][]byte{{0, 0, 1, 0, 0}, {0, 1, 1, 0, 1, ChainHandover, 2, 1}} {
		env, err := Parse(chainFrom(f, account, devs, s))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(env.Body)
	}
	many, _ := proto.Marshal(&pb.DeviceList{Revoked: make([][]byte, 4000)})
	f.Add(many)
	f.Fuzz(func(t *testing.T, body []byte) {
		env, err := Seal(LabelDevices, account, 5, fixedTime+hour, body)
		if err != nil {
			return
		}
		if dl, err := VerifyKeptDeviceList(env); err == nil {
			held(t, dl)
		}
	})
}
