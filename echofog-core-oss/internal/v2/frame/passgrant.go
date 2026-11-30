package frame

import "google.golang.org/protobuf/encoding/protowire"

// MaxPassGrant is the largest payload of PASS_GRANT.
const MaxPassGrant = 64

// PassGrantSecretLen is the length of a pass secret.
const PassGrantSecretLen = 16

// PassGrant is the payload of PASS_GRANT (drafts/reach-card.md §4 and §6, W1):
// PassGrant { bytes secret = 1; uint64 not_after = 2; }, not_after in unix seconds. The secret is
// a credential: it is never logged.
type PassGrant struct {
	Secret   []byte
	NotAfter uint64
}

// Append encodes g canonically: fields in ascending order, default values omitted.
func (g PassGrant) Append(b []byte) []byte {
	if len(g.Secret) > 0 {
		b = protowire.AppendTag(b, 1, protowire.BytesType)
		b = protowire.AppendBytes(b, g.Secret)
	}
	return pbUint(b, 2, g.NotAfter)
}

// ParsePassGrant decodes PASS_GRANT, skipping unknown fields (versioning.md §3.5). The secret is a
// copy of its own.
func ParsePassGrant(p []byte) (PassGrant, error) {
	var g PassGrant
	if len(p) > MaxPassGrant {
		return PassGrant{}, malformed("pass_grant too long")
	}
	err := pbWalk(p, func(num protowire.Number, typ protowire.Type, v uint64, s []byte) error {
		switch num {
		case 1:
			if typ != protowire.BytesType || len(s) != PassGrantSecretLen {
				return malformed("pass_grant.secret")
			}
			g.Secret = append([]byte(nil), s...)
		case 2:
			if typ != protowire.VarintType {
				return malformed("pass_grant.not_after")
			}
			g.NotAfter = v
		}
		return nil
	})
	if err != nil {
		return PassGrant{}, err
	}
	if g.Secret == nil || g.NotAfter == 0 {
		return PassGrant{}, malformed("pass_grant: a field is missing")
	}
	return g, nil
}
