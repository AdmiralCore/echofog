package routepolicy

import (
	"crypto/ed25519"
	"time"
)

// MaxManifestRules bounds a rules file carried by a release manifest (Release.route_rules).
const MaxManifestRules = 8192

// ParseManifest reads a rules file that arrived in a release manifest (SURV-8). It is ParseAt with
// the manifest's size bound and one more refusal: a file that is already expired is not taken (it
// would verify no entry and only pin an old table). minSeq is the seq of the active table; a lower
// seq is a rollback, an equal one a reload. The manifest's own signatures are checked by the release
// package; this is the second, independent check under the curator's key.
func ParseManifest(data []byte, pub ed25519.PublicKey, minSeq uint64, now func() time.Time) (*Rules, error) {
	if len(data) > MaxManifestRules {
		return nil, bad("size %d is above the manifest bound %d", len(data), MaxManifestRules)
	}
	r, err := ParseAt(data, pub, minSeq, now)
	if err != nil {
		return nil, err
	}
	if r.Expired() {
		return nil, bad("expired")
	}
	return r, nil
}

// NetSource says where the effective network class comes from.
type NetSource uint8

const (
	NetSourceNone     NetSource = iota // nothing set: unknown, counts as wired
	NetSourcePlatform                  // the platform's report (SIM, TRANSPORT_CELLULAR)
	NetSourceUser                      // the user's setting; it beats the platform
)

func (s NetSource) String() string {
	switch s {
	case NetSourcePlatform:
		return "platform"
	case NetSourceUser:
		return "user"
	}
	return "none"
}
