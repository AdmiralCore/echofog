package convlog

import (
	"bytes"
	"encoding/json"
	"errors"
	"time"

	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

// A member's own profile in a group (docs/protocol/v2/member-profile.md): its name, a small picture and
// a contact permit. The record is the member's own; the last one in the order of the log counts.

// KindMemberProfile is the kind of a member's own profile record (body MemberProfileBody).
const KindMemberProfile uint32 = 16

// Limits of a profile record (member-profile.md §2).
const (
	MaxMemberProfileBody   = 20 << 10
	MaxMemberAvatar        = 16 << 10
	memberProfileEvery     = 10 * time.Minute
	maxContactPermitLength = 7 * 24 * time.Hour
)

// MemberProfile is a member's name, avatar and contact permit as the log has them.
type MemberProfile struct {
	Name   string         `json:"n"`
	Avatar []byte         `json:"a,omitempty"`
	Permit *ContactPermit `json:"p,omitempty"`
	Reg    Reg            `json:"r"`
	ID     string         `json:"i"`
}

// ValidMemberProfile says whether a record's values are within the limits. It does not depend on the
// receiver's settings: every member reaches the same verdict. clockMs is the record's own clock.
func ValidMemberProfile(name string, avatar []byte, permit *ContactPermit, clockMs int64) bool {
	if !ValidGroupMeta(name, "") || len(avatar) > MaxMemberAvatar || !validPicture(avatar) {
		return false
	}
	if permit == nil {
		return true
	}
	return len(permit.Key) == 32 && permit.Group != "" && len(permit.Group) <= 128 &&
		permit.Until > 0 && permit.Until*1000 <= clockMs+int64(maxContactPermitLength/time.Millisecond)
}

// validPicture: no picture, or a JPEG or a WebP.
func validPicture(p []byte) bool {
	if len(p) == 0 {
		return true
	}
	jpeg := len(p) >= 3 && p[0] == 0xFF && p[1] == 0xD8 && p[2] == 0xFF
	webp := len(p) >= 12 && bytes.Equal(p[:4], []byte("RIFF")) && bytes.Equal(p[8:12], []byte("WEBP"))
	return jpeg || webp
}

// PermitValid says whether a contact permit lets a contact request through at the time now (Unix seconds).
func PermitValid(p *ContactPermit, now int64) bool {
	return p != nil && len(p.Key) == 32 && p.Group != "" && p.Until > now
}

// applyMemberProfile takes a profile record of a member who is in the group at its place in the log.
func (t *txn) applyMemberProfile(e *Event, id, author string, rights Rights) error {
	if t.c.Kind != KindGroup || !rights.Member {
		return ErrForbidden
	}
	var b MemberProfileBody
	if len(e.Body) > MaxMemberProfileBody || proto.Unmarshal(e.Body, &b) != nil ||
		!ValidMemberProfile(b.Name, b.Avatar, b.Permit, e.TsMs) {
		return ErrBadBody
	}
	key := memberProfileKey(t.bc, author)
	next := MemberProfile{Name: b.Name, Avatar: b.Avatar, Permit: b.Permit, Reg: Reg{L: e.Lamport, A: author, S: e.Seq, TS: e.TsMs}, ID: id}
	if raw, ok := t.read(key); ok {
		var cur MemberProfile
		if json.Unmarshal(raw, &cur) == nil {
			if d := next.Reg.TS - cur.Reg.TS; cur.ID != id && d > -int64(memberProfileEvery/time.Millisecond) && d < int64(memberProfileEvery/time.Millisecond) {
				return ErrBadBody // a second record within ten minutes: the first one stays
			}
			if !(next.Reg.after(cur.Reg) || !cur.Reg.after(next.Reg) && id < cur.ID) {
				return nil // an older record: the newer one stays
			}
		}
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	t.put(key, raw)
	return nil
}

// MemberProfile is the profile the log holds for a member; false: none.
func (l *Log) MemberProfile(c Conv, peer types.PeerID) (MemberProfile, bool) {
	if c.Kind != KindGroup {
		return MemberProfile{}, false
	}
	l.views.RLock()
	defer l.views.RUnlock()
	raw, err := l.st.Get(memberProfileKey(l.bc(c.ID), peerHex(peer)))
	var p MemberProfile
	if err != nil || json.Unmarshal(raw, &p) != nil {
		return MemberProfile{}, false
	}
	return p, true
}

// AppendMemberProfile writes the caller's own profile: name, picture (may be empty) and contact permit (may be nil).
func (l *Log) AppendMemberProfile(c Conv, name string, avatar []byte, permit *ContactPermit) ([]byte, EventID, error) {
	if c.Kind != KindGroup || !ValidMemberProfile(name, avatar, permit, time.Now().UnixMilli()) {
		return nil, EventID{}, ErrBadBody
	}
	body, err := proto.Marshal(&MemberProfileBody{Name: name, Avatar: avatar, Permit: permit})
	if err != nil || len(body) > MaxMemberProfileBody {
		return nil, EventID{}, ErrBadBody
	}
	return l.Append(c, Draft{Kind: KindMemberProfile, Body: body})
}

var errStrippedProfile = errors.New("convlog: a member profile record without its body")

func memberProfileKey(bc, author string) []byte { return bs(pfxMemProf + bc + "/" + author) }
