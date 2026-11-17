package routepolicy

import (
	"crypto/ed25519"
	"time"
)

// MaxManifestRules bounds a rules file carried by a release manifest (Release.route_rules).
const MaxManifestRules = 8192

// ParseManifest reads a rules file that arrived in a release manifest (SURV-8). Not implemented yet.
func ParseManifest(data []byte, pub ed25519.PublicKey, minSeq uint64, now func() time.Time) (*Rules, error) {
	return nil, bad("not implemented")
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
