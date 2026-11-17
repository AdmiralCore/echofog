package node

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/echofog/echofog-core/internal/v2/keys"
	rp "github.com/echofog/echofog-core/internal/v2/routepolicy"
)

// buildRouteRulesKey is the curator's rules key of the build. It is empty in the source tree: the
// owner's key is not created or written here (SURV-8b). An empty key means signed route rules from a
// manifest are not taken (fail closed) unless the profile names a key.
var buildRouteRulesKey ed25519.PublicKey

// routeRulesKey resolves the rules key of the profile: node.json "release.rules_key" (hex, 32 bytes),
// else the build's key, else none (rules are then not taken). A mistyped key is an error, as for the
// release keys: it is a trust root, and a silent fallback would look like a build without one. The
// rules key must differ from every release key (AD18: the keys are separate).
func routeRulesKey(set releaseSetting, release ...[]byte) (ed25519.PublicKey, error) {
	var k ed25519.PublicKey
	if s := strings.TrimSpace(set.RulesKey); s != "" {
		raw, err := hex.DecodeString(s)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return nil, errors.New("the rules key must be 64 hex characters (an Ed25519 public key)")
		}
		k = ed25519.PublicKey(raw)
	} else if len(buildRouteRulesKey) == ed25519.PublicKeySize {
		k = append(ed25519.PublicKey(nil), buildRouteRulesKey...)
	}
	for _, r := range release {
		if k != nil && bytes.Equal(r, k) {
			return nil, errors.New("the rules key must not be a release key")
		}
	}
	return k, nil
}

// akeyBytes lists the raw bytes of release keys.
func akeyBytes(ks []keys.AKey) [][]byte {
	out := make([][]byte, len(ks))
	for i, k := range ks {
		out[i] = k.Key()
	}
	return out
}

// netClassOf parses the user's network class setting: "" automatic, "wired" or "mobile".
func netClassOf(s string) (rp.NetClass, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "":
		return rp.NetUnknown, nil
	case "wired":
		return rp.NetWired, nil
	case "mobile":
		return rp.NetMobile, nil
	}
	return rp.NetUnknown, fmt.Errorf("network class %q: wired, mobile or empty (automatic)", s)
}

// NetClassStatus is the "network class" setting of protocol 2 (SURV-8b).
type NetClassStatus struct {
	Protocol int `json:"protocol"`
	// Choice is the saved setting: "" automatic, "wired" or "mobile".
	Choice string `json:"choice,omitempty"`
	// Effective and Source come from the running node: the class in force and where it comes from
	// (user, platform or none).
	Effective string `json:"effective,omitempty"`
	Source    string `json:"source,omitempty"`
}

// GetNetClass reports the network class setting. At protocol 1 it only returns Protocol 1.
func (n *NodeApi) GetNetClass() (NetClassStatus, error) {
	st := NetClassStatus{Protocol: 1}
	if n.node == nil || n.node.Cfg == nil {
		return st, errors.New("node not started")
	}
	if !n.node.Cfg.IsV2() {
		return st, nil
	}
	st.Protocol = 2
	dir := n.v2Dir()
	if dir == "" {
		return st, errors.New("v2 settings: no profile directory")
	}
	set, err := loadV2Settings(dir)
	if err != nil {
		return st, err
	}
	st.Choice = set.NetClass
	n.v2l.Lock()
	s := n.v2s
	n.v2l.Unlock()
	if s != nil && s.rt != nil {
		st.Effective = s.rt.NetClass().Effective().String()
		st.Source = s.rt.NetClassSource().String()
	}
	return st, nil
}

// SetNetClass saves the user's network class and applies it to the running node at once. "" is
// automatic: the platform report applies again (Android SIM, T12.8), else wired. The user's setting
// outranks the platform's.
func (n *NodeApi) SetNetClass(choice string) error {
	if n.node == nil || n.node.Cfg == nil {
		return errors.New("node not started")
	}
	if !n.node.Cfg.IsV2() {
		return ErrV2NotBuilt
	}
	c, err := netClassOf(choice)
	if err != nil {
		return &v2UserError{msg: "Класс сети: «проводная», «мобильная» или автоматически"}
	}
	choice = strings.ToLower(strings.TrimSpace(choice))
	if err := updateV2Settings(n.v2Dir(), func(s *v2Settings) { s.NetClass = choice }); err != nil {
		return err
	}
	n.v2l.Lock()
	s := n.v2s
	n.v2l.Unlock()
	if s != nil && s.rt != nil {
		if c == rp.NetUnknown {
			s.rt.ClearNetClass()
		} else {
			s.rt.SetNetClass(c)
		}
	}
	return nil
}
