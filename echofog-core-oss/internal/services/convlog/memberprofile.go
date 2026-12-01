package convlog

import "github.com/echofog/echofog-core/internal/types"

// KindMemberProfile is the kind of a member's own profile record (body MemberProfileBody; see
// docs/protocol/v2/member-profile.md). Stub: the red commit; the rules come with the fix.
const KindMemberProfile uint32 = 16

// MemberProfile is a member's name, avatar and contact permit as the log has them.
type MemberProfile struct {
	Name   string
	Avatar []byte
	Permit *ContactPermit
	Reg    Reg
	ID     string
}

// AppendMemberProfile writes the caller's own profile (stub).
func (l *Log) AppendMemberProfile(c Conv, name string, avatar []byte, permit *ContactPermit) ([]byte, EventID, error) {
	return nil, EventID{}, ErrBadBody
}

// MemberProfile is the profile the log holds for a member (stub).
func (l *Log) MemberProfile(c Conv, peer types.PeerID) (MemberProfile, bool) {
	return MemberProfile{}, false
}

// PermitValid says whether a contact permit lets a contact request through at the time now (stub).
func PermitValid(p *ContactPermit, now int64) bool { return false }
