package devlink

import (
	"bytes"
	"strings"
	"testing"
)

func fuzzSession() *session {
	return &session{code: "000000", key: bytes.Repeat([]byte{7}, 32), aad: []byte("aad")}
}

// FuzzParseInvitation: the text of a QR comes from anywhere. Reading it must not panic, and what is accepted
// must read the same again after it is written out.
func FuzzParseInvitation(f *testing.F) {
	p, _ := Begin([]byte("device-key"), t0)
	f.Add(p.Invitation().String())
	inv := p.Invitation()
	inv.GuestAccount, inv.GuestIntro = bytes.Repeat([]byte{1}, 32), []byte("intro")
	f.Add(inv.String())
	f.Add(Scheme + "?d=AA&k=AA&n=AA&e=1")
	f.Add(Scheme + "?" + strings.Repeat("d=A&", 3000))
	f.Add("")
	f.Add(Scheme)
	f.Fuzz(func(t *testing.T, s string) {
		in, err := ParseInvitation(s)
		if err != nil {
			return
		}
		back, err := ParseInvitation(in.String())
		if err != nil || !bytes.Equal(back.Device, in.Device) || back.Nonce != in.Nonce || !bytes.Equal(back.Eph, in.Eph) {
			t.Fatalf("an accepted invitation does not read the same again: %v", err)
		}
	})
}

type blobChan struct{ b []byte }

func (c blobChan) Put(string, []byte) error         { return nil }
func (c blobChan) Get(string) ([]byte, bool, error) { return c.b, true, nil }

// FuzzPollAnswer: the answer of the main device is any bytes in the channel. Polling must not panic; a taken
// answer gives a six-digit code.
func FuzzPollAnswer(f *testing.F) {
	f.Add([]byte{})
	f.Add(bytes.Repeat([]byte{9}, 32))
	f.Add(make([]byte, 32)) // the zero point
	f.Add(bytes.Repeat([]byte{1}, 1<<10))
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := Begin([]byte("device-key"), t0)
		if err != nil {
			t.Fatal(err)
		}
		code, err := p.Poll(blobChan{b}, t0)
		if err == nil && len(code) != 6 {
			t.Fatalf("code %q", code)
		}
	})
}

// FuzzOpenPackage: the sealed package opens only with its key; a cut, a changed or a longer one never does.
func FuzzOpenPackage(f *testing.F) {
	s := fuzzSession()
	good := pkg()
	good.V = 1
	sealed, _ := seal(s, good)
	if _, err := open(s, sealed); err != nil {
		f.Fatalf("the seed does not open: %v", err)
	}
	f.Add(sealed, true)
	f.Add(sealed[:len(sealed)-1], true)
	f.Add(append(append([]byte{}, sealed...), 0), true)
	f.Add(sealed, false)
	f.Add([]byte{}, true)
	f.Fuzz(func(t *testing.T, b []byte, rightKey bool) {
		k := fuzzSession()
		if !rightKey {
			k.key = bytes.Repeat([]byte{8}, 32)
		}
		pk, err := open(k, b)
		if err != nil {
			return
		}
		if !rightKey || pk.V != 1 {
			t.Fatalf("a package opened with %v key: %+v", rightKey, pk)
		}
		// the nonce differs in every fuzz process, so the content is compared, not the bytes
		if !bytes.Equal(pk.Root, pkg().Root) || !bytes.Equal(pk.List, pkg().List) {
			t.Fatalf("a package nobody sealed opened: %+v", pk)
		}
	})
}

// FuzzInboxTake: letters of the guest channel are any text of a personal message.
func FuzzInboxTake(f *testing.F) {
	f.Add("fogl1|pkg|0/1|AAAA")
	f.Add("fogl1|pkg|0/2|AAAA")
	f.Add("fogl1|pkg|1/2|AAAA")
	f.Add("fogl1||0/1|")
	f.Add("fogl1|x|-1/3|")
	f.Add("fogl1|x|0/99999999|")
	f.Add("")
	f.Fuzz(func(t *testing.T, a string) {
		var b Inbox
		b.Take(a)
		b.Take(strings.Replace(a, "0/", "1/", 1))
		_, _, _ = b.Get("pkg")
	})
}
