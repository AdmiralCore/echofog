package chatpb

import (
	"bytes"
	"strings"
	"unicode"

	"google.golang.org/protobuf/encoding/protowire"
)

const innerIntroField = 7

// checkIntro checks the intro of a parsed Inner; b is the serialised Inner.
func checkIntro(b []byte, m *Inner) error {
	// the size as it came, unknown fields included
	if n := fieldLen(b, innerIntroField); n > MaxIntro {
		return invalid("intro of %d bytes", n)
	}
	// a message with an intro lies in a bucket of at most MaxIntroBucket: a longer one sends the
	// intro in an envelope of its own first
	var sm *SecureMessage
	if len(m.GetRatchet()) != 0 {
		p, err := ParseSecureMessage(m.GetRatchet())
		if err != nil {
			return err
		}
		sm = p
	} else {
		p, err := ParseX3DHInit(m.GetPqxdhInit())
		if err != nil {
			return err
		}
		sm = p.GetInitialCiphertext()
	}
	if n := len(sm.GetCiphertext()); n > MaxIntroBucket+MinCiphertext {
		return invalid("an intro beside a ciphertext of %d bytes", n)
	}
	in := m.GetIntro()
	for _, e := range []struct {
		b   []byte
		max int
	}{{in.GetDevices(), MaxIntro}, {in.GetPrekeys(), MaxIntro}, {in.GetAnchors(), MaxIntroAnchors}} {
		if len(e.b) == 0 || len(e.b) > e.max {
			return invalid("intro object of %d bytes", len(e.b))
		}
	}
	if err := checkQueueRef(in.GetPrivate(), QueueRole_QUEUE_ROLE_PRIVATE); err != nil {
		return err
	}
	if err := checkQueueRef(in.GetRecovery(), QueueRole_QUEUE_ROLE_RECOVERY); err != nil {
		return err
	}
	if len(in.GetMeetSecret()) != MeetSecretLen {
		return invalid("meeting secret of %d bytes", len(in.GetMeetSecret()))
	}
	return nil
}

// fieldLen is the length of the last length-delimited field num of a message that parsed.
func fieldLen(b []byte, num protowire.Number) int {
	size := 0
	for len(b) > 0 {
		n, typ, l := protowire.ConsumeTag(b)
		if l < 0 {
			return size
		}
		b = b[l:]
		l = protowire.ConsumeFieldValue(n, typ, b)
		if l < 0 {
			return size
		}
		if n == num && typ == protowire.BytesType {
			v, _ := protowire.ConsumeBytes(b)
			size = len(v)
		}
		b = b[l:]
	}
	return size
}

func checkQueueRef(q *QueueRef, role QueueRole) error {
	if role < QueueRole_QUEUE_ROLE_LINK || role > QueueRole_QUEUE_ROLE_SPACE || q.GetRole() != role ||
		len(q.GetAnchor()) != KeyLen || len(q.GetQueue()) != QueueIDLen || q.GetNotAfter() == 0 {
		return invalid("queue reference of a wrong shape")
	}
	return nil
}

// checkPersonalParts checks the card hash, the profile and the call signal of a personal message.
func checkPersonalParts(m *PersonalMessageProto) error {
	if n := len(m.GetCardHash()); n != 0 && n != CardHashLen {
		return invalid("card hash of %d bytes", n)
	}
	parts := 0
	for _, set := range []bool{m.GetControl() != nil, m.GetProfile() != nil, m.GetCall() != nil} {
		if set {
			parts++
		}
	}
	if parts > 1 {
		return invalid("more than one of control, profile and call")
	}
	if p := m.GetProfile(); p != nil {
		if p.GetVersion() == 0 || p.GetName() != "" && !validName(p.GetName()) {
			return invalid("profile without a version or with a bad name")
		}
		if a := p.GetAvatar(); len(a) > MaxAvatar || len(a) != 0 && !isPicture(a) {
			return invalid("avatar of %d bytes or of another format", len(a))
		}
	}
	if c := m.GetCall(); c != nil {
		return checkCall(c)
	}
	return nil
}

func checkCall(c *CallSignal) error {
	if !ValidCallID(c.GetCallId()) {
		return invalid("call id of a wrong form")
	}
	if k := c.GetKind(); k < CallKind_CALL_KIND_INVITE || k > CallKind_CALL_KIND_CANCEL {
		return invalid("call signal of kind %d", k)
	}
	switch n := len(c.GetCoordinator()); {
	case n == KeyLen:
	case n == 0 && c.GetKind() != CallKind_CALL_KIND_INVITE:
	default:
		return invalid("coordinator of %d bytes", n)
	}
	if n := len(c.GetAnsweredBy()); n != 0 && (n != KeyLen || c.GetKind() != CallKind_CALL_KIND_CANCEL) {
		return invalid("answered_by of %d bytes in a signal of kind %d", n, c.GetKind())
	}
	return nil
}

// ValidCallID reports whether s has the form of a call id: 1..MaxCallID ASCII letters, digits, dots,
// hyphens and underscores.
func ValidCallID(s string) bool {
	if len(s) < 1 || len(s) > MaxCallID {
		return false
	}
	for _, c := range []byte(s) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// validName: 1..MaxProfileName characters, no space at the ends, no control characters, line
// separators or direction overrides.
func validName(s string) bool {
	n := 0
	for _, r := range s {
		n++
		if unicode.IsControl(r) || r == 0x2028 || r == 0x2029 || r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069 {
			return false
		}
	}
	return n >= 1 && n <= MaxProfileName && strings.TrimSpace(s) == s
}

// isPicture: a JPEG or a WebP.
func isPicture(p []byte) bool {
	jpeg := len(p) >= 3 && p[0] == 0xFF && p[1] == 0xD8 && p[2] == 0xFF
	webp := len(p) >= 12 && bytes.Equal(p[:4], []byte("RIFF")) && bytes.Equal(p[8:12], []byte("WEBP"))
	return jpeg || webp
}
