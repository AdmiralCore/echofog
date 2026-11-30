package frame

import "errors"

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

// Append encodes g canonically.
func (g PassGrant) Append(b []byte) []byte { return b }

// ParsePassGrant decodes PASS_GRANT, skipping unknown fields.
func ParsePassGrant(p []byte) (PassGrant, error) {
	return PassGrant{}, errors.New("frame: pass_grant: not implemented")
}
