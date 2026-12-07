package chatpb

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
)

func fill(n int, b byte) []byte { return bytes.Repeat([]byte{b}, n) }

func queueRef(role QueueRole) *QueueRef {
	return &QueueRef{Anchor: fill(32, 1), Queue: fill(16, 2), Role: role, NotAfter: 1_800_000_000}
}

func goodIntro() *Intro {
	return &Intro{Devices: fill(300, 1), Prekeys: fill(1700, 2), Anchors: fill(400, 3),
		Private: queueRef(QueueRole_QUEUE_ROLE_PRIVATE), Recovery: queueRef(QueueRole_QUEUE_ROLE_RECOVERY), MeetSecret: fill(16, 4)}
}

// ratchetOf is a SecureMessage whose ciphertext holds a plaintext of n bytes.
func ratchetOf(t *testing.T, n int) []byte {
	return mustMarshal(t, &SecureMessage{Header: &RatchetHeader{RatchetKey: fill(32, 5)}, Ciphertext: fill(n+MinCiphertext, 6)})
}

func initOf(t *testing.T, n int) []byte {
	return mustMarshal(t, &X3DHInit{EphemeralKey: fill(32, 1), IdentityKey: fill(32, 2), KemCiphertext: fill(KEMCiphertextLen, 3), KemKeyId: fill(32, 4),
		InitialCiphertext: &SecureMessage{Header: &RatchetHeader{RatchetKey: fill(32, 5)}, Ciphertext: fill(n+MinCiphertext, 6)}})
}

func introInner(t *testing.T, f func(i *Inner)) []byte {
	i := goodInner()
	i.Ratchet = ratchetOf(t, 256)
	i.Intro = goodIntro()
	f(i)
	return mustMarshal(t, i)
}

func TestParseInnerIntro(t *testing.T) {
	m, err := ParseInner(introInner(t, func(*Inner) {}))
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(m.GetIntro(), goodIntro()) {
		t.Fatalf("%v", m.GetIntro())
	}
	// an Intro of exactly n serialised bytes
	sized := func(n int) func(i *Inner) {
		return func(i *Inner) {
			i.Intro.Prekeys = fill(3000, 2)
			i.Intro.Prekeys = fill(3000+n-proto.Size(i.Intro), 2)
			if proto.Size(i.Intro) != n {
				t.Fatalf("intro of %d bytes, want %d", proto.Size(i.Intro), n)
			}
		}
	}
	if _, err := ParseInner(introInner(t, sized(MaxIntro))); err != nil {
		t.Fatalf("intro of %d bytes: %v", MaxIntro, err)
	}
	// prekeys/2 with two ML-KEM keys, the device list and the anchors: well above the old 4096
	if _, err := ParseInner(introInner(t, sized(6000))); err != nil {
		t.Fatalf("intro of 6000 bytes: %v", err)
	}
	// the first message with an intro lies in a bucket of at most 16384 bytes
	for name, body := range map[string]func(i *Inner){
		"ratchet at the bucket": func(i *Inner) { i.Ratchet = ratchetOf(t, MaxIntroBucket) },
		"init at the bucket":    func(i *Inner) { i.Ratchet, i.PqxdhInit = nil, initOf(t, MaxIntroBucket) },
		"no intro, large":       func(i *Inner) { i.Intro, i.Ratchet = nil, ratchetOf(t, 57344) },
	} {
		if _, err := ParseInner(introInner(t, body)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]func(i *Inner){
		"intro above its limit":     sized(MaxIntro + 1),
		"ratchet above the bucket":  func(i *Inner) { i.Ratchet = ratchetOf(t, MaxIntroBucket+1) },
		"init above the bucket":     func(i *Inner) { i.Ratchet, i.PqxdhInit = nil, initOf(t, MaxIntroBucket+1) },
		"a body that does not read": func(i *Inner) { i.Ratchet = []byte("x") },
		"no devices":                func(i *Inner) { i.Intro.Devices = nil },
		"no prekeys":                func(i *Inner) { i.Intro.Prekeys = nil },
		"no anchors":                func(i *Inner) { i.Intro.Anchors = nil },
		"anchors above 640":         func(i *Inner) { i.Intro.Anchors = fill(641, 3) },
		"no private queue":          func(i *Inner) { i.Intro.Private = nil },
		"no recovery queue":         func(i *Inner) { i.Intro.Recovery = nil },
		"queues swapped":            func(i *Inner) { i.Intro.Private, i.Intro.Recovery = i.Intro.Recovery, i.Intro.Private },
		"short anchor":              func(i *Inner) { i.Intro.Private.Anchor = fill(31, 1) },
		"short queue":               func(i *Inner) { i.Intro.Recovery.Queue = fill(15, 2) },
		"queue without an end":      func(i *Inner) { i.Intro.Private.NotAfter = 0 },
		"short secret":              func(i *Inner) { i.Intro.MeetSecret = fill(15, 4) },
		"long secret":               func(i *Inner) { i.Intro.MeetSecret = fill(17, 4) },
	}
	for name, f := range bad {
		if _, err := ParseInner(introInner(t, f)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

var (
	jpegHead = []byte{0xFF, 0xD8, 0xFF}
	webpHead = []byte("RIFF\x00\x00\x00\x00WEBP")
)

func picture(head []byte, n int) []byte {
	return append(bytes.Clone(head), make([]byte, n-len(head))...)
}

func TestParsePersonalNewTypes(t *testing.T) {
	pad := func(m *PersonalMessageProto) []byte {
		b, err := PadPersonal(m)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	prof := func(p *Profile) *PersonalMessageProto { return &PersonalMessageProto{Id: "x", Profile: p} }
	call := func(c *CallSignal) *PersonalMessageProto { return &PersonalMessageProto{Id: "x", Call: c} }
	queues := func(n int, f func(q *QueueRef)) *PersonalMessageProto {
		l := &MailboxQueues{}
		for range n {
			q := queueRef(QueueRole_QUEUE_ROLE_SPACE)
			if f != nil {
				f(q)
			}
			l.Queues = append(l.Queues, q)
		}
		return &PersonalMessageProto{Id: "x", Control: &Control{Kind: &Control_Mailboxes{Mailboxes: l}}}
	}
	id := "call_" + strings.Repeat("a", 64)
	invite := &CallSignal{CallId: id, Kind: CallKind_CALL_KIND_INVITE, Coordinator: fill(32, 9)}
	good := map[string]*PersonalMessageProto{
		"jpeg profile":      prof(&Profile{Version: 1, Name: "Имя", Avatar: picture(jpegHead, MaxAvatar)}),
		"webp profile":      prof(&Profile{Version: 2, Name: strings.Repeat("я", MaxProfileName), Avatar: picture(webpHead, 100)}),
		"no avatar":         prof(&Profile{Version: 3, Name: "n"}),
		"presence hidden":   prof(&Profile{Version: 4, HidesPresence: true}),
		"no name":           prof(&Profile{Version: 5}), // none was given: the flag may travel alone
		"invite":            call(invite),
		"ringing":           call(&CallSignal{CallId: id, Kind: CallKind_CALL_KIND_RINGING}),
		"accept":            call(&CallSignal{CallId: id, Kind: CallKind_CALL_KIND_ACCEPT}),
		"decline":           call(&CallSignal{CallId: id, Kind: CallKind_CALL_KIND_DECLINE}),
		"cancel":            call(&CallSignal{CallId: "d1." + strings.Repeat("0", 64), Kind: CallKind_CALL_KIND_CANCEL}),
		"id of 128 bytes":   call(&CallSignal{CallId: strings.Repeat("a", MaxCallID), Kind: CallKind_CALL_KIND_CANCEL}),
		"card hash":         {Id: "x", Text: "t", CardHash: fill(8, 1)},
		"eight queues":      queues(MaxMailboxQueues, nil),
		"old text, no hash": {Id: "x", Text: "t"},
	}
	for name, m := range good {
		got, err := ParsePersonal(pad(m))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got.Pad = nil
		if !proto.Equal(got, m) {
			t.Errorf("%s: changed on the way", name)
		}
	}
	bad := map[string]*PersonalMessageProto{
		"avatar of 16 KB + 1":          prof(&Profile{Version: 1, Name: "n", Avatar: picture(jpegHead, MaxAvatar+1)}),
		"avatar of another kind":       prof(&Profile{Version: 1, Name: "n", Avatar: []byte("\x89PNG\r\n\x1a\n0000")}),
		"name of 65 characters":        prof(&Profile{Version: 1, Name: strings.Repeat("я", MaxProfileName+1)}),
		"control in the name":          prof(&Profile{Version: 1, Name: "a\nb"}),
		"no version":                   prof(&Profile{Name: "n"}),
		"no call id":                   call(&CallSignal{Kind: CallKind_CALL_KIND_CANCEL}),
		"call id of 129 bytes":         call(&CallSignal{CallId: strings.Repeat("a", MaxCallID+1), Kind: CallKind_CALL_KIND_CANCEL}),
		"space in the call id":         call(&CallSignal{CallId: "a b", Kind: CallKind_CALL_KIND_CANCEL}),
		"slash in the call id":         call(&CallSignal{CallId: "a/b", Kind: CallKind_CALL_KIND_CANCEL}),
		"letters beyond ASCII":         call(&CallSignal{CallId: "звонок", Kind: CallKind_CALL_KIND_CANCEL}),
		"no kind":                      call(&CallSignal{CallId: id}),
		"kind 6":                       call(&CallSignal{CallId: id, Kind: 6}),
		"invite without a coordinator": call(&CallSignal{CallId: id, Kind: CallKind_CALL_KIND_INVITE}),
		"short coordinator":            call(&CallSignal{CallId: id, Kind: CallKind_CALL_KIND_ACCEPT, Coordinator: fill(31, 9)}),
		"card hash of 7":               {Id: "x", CardHash: fill(7, 1)},
		"card hash of 9":               {Id: "x", CardHash: fill(9, 1)},
		"profile and call":             {Id: "x", Profile: &Profile{Version: 1, Name: "n"}, Call: invite},
		"profile and control":          {Id: "x", Profile: &Profile{Version: 1, Name: "n"}, Control: &Control{Kind: &Control_Reset_{Reset_: &Reset{}}}},
		"nine queues":                  queues(MaxMailboxQueues+1, nil),
		"no queue":                     queues(0, nil),
		"queue without a role":         queues(1, func(q *QueueRef) { q.Role = 0 }),
		"queue of role 5":              queues(1, func(q *QueueRef) { q.Role = 5 }),
		"queue of a short id":          queues(1, func(q *QueueRef) { q.Queue = fill(15, 1) }),
		"queue without an anchor":      queues(1, func(q *QueueRef) { q.Anchor = nil }),
		"queue without an end":         queues(1, func(q *QueueRef) { q.NotAfter = 0 }),
	}
	for name, m := range bad {
		if _, err := ParsePersonal(pad(m)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParseSealedEnvelopeKEM(t *testing.T) {
	env := func(n int) []byte {
		return mustMarshal(t, &SealedEnvelope{To: fill(32, 1), Eph: fill(32, 2), Box: fill(100, 3), Kem: fill(n, 4)})
	}
	for _, n := range []int{0, KEMCiphertextLen} {
		if _, err := ParseSealedEnvelope(env(n)); err != nil {
			t.Errorf("kem of %d: %v", n, err)
		}
	}
	for _, n := range []int{1, KEMCiphertextLen - 1, KEMCiphertextLen + 1} {
		if _, err := ParseSealedEnvelope(env(n)); !errors.Is(err, ErrInvalid) {
			t.Errorf("kem of %d: %v", n, err)
		}
	}
}

func TestParsePersonalAddressRequest(t *testing.T) {
	ask := func(n int) []byte {
		b, err := PadPersonal(&PersonalMessageProto{Id: "x", Control: &Control{Kind: &Control_AddressRequest{AddressRequest: &AddressRequest{Nonce: fill(n, 7)}}}})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	m, err := ParsePersonal(ask(AddressNonceLen))
	if err != nil || len(m.GetControl().GetAddressRequest().GetNonce()) != 8 {
		t.Fatalf("%v %v", m, err)
	}
	for _, n := range []int{0, AddressNonceLen - 1, AddressNonceLen + 1} {
		if _, err := ParsePersonal(ask(n)); !errors.Is(err, ErrInvalid) {
			t.Errorf("nonce of %d bytes: %v", n, err)
		}
	}
}
