package node

import (
	"os"
	"strings"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/pkg/node"
)

func GetDefaultConfig(profileName string) *config.AppConfig {
	return config.DefaultConfig(profileName)
}

// appProtocol is the protocol of an app profile that saved no choice: 2. Protocol 1 is out of date
// and is taken only when asked for (the settings, ECHOFOG_PROTOCOL=1, the launch flag), and for a
// profile with its own route (a proxy, Tor, anonymous mode, an own relay), which protocol 2 does
// not support yet. config.DefaultConfig keeps its own default: the v1 server and its tools build
// on it.
func appProtocol(c *config.AppConfig, saved persistedSettings) int {
	switch strings.TrimSpace(os.Getenv("ECHOFOG_PROTOCOL")) {
	case "1":
		return config.ProtocolV1
	case "2":
		return config.ProtocolV2
	}
	if usesOwnRoute(c, saved) {
		return config.ProtocolV1
	}
	return config.ProtocolV2
}

// GetConfiguredConfig is what the desktop passes to pkg/node.NewNode: the defaults plus the
// settings saved for the profile, including protocol. Reading them here means the node is built
// already knowing whether it may start the v1 network; NewNodeApi applies the same file again.
func GetConfiguredConfig(profileName string) *config.AppConfig {
	cfg := config.DefaultConfig(profileName)
	loadPersistedSettings(cfg)
	saved := savedSettings(cfg)
	if forcedProtocol.Load() == 0 && saved.Protocol != config.ProtocolV1 && saved.Protocol != config.ProtocolV2 {
		cfg.Protocol = appProtocol(cfg, saved)
	}
	return cfg
}

func GetAvailableProfiles() ([]string, error) {
	return config.GetAvailableProfiles()
}

// VerifyProfilePassword reports nil when appPassword unlocks the named profile's identity. It is a
// cheap check (no node is started) used to gate destructive actions behind the app password.
func VerifyProfilePassword(profileName, appPassword string) error {
	return node.VerifyProfilePassword(config.DefaultConfig(profileName), []byte(appPassword))
}

// ErrKeyDamaged is what a password check gives where no password can open the profile.
var ErrKeyDamaged = node.ErrKeyDamaged

// ProfileKeyDamaged reports that no password can open the named profile: its key file is damaged
// and nothing else gives the key back.
func ProfileKeyDamaged(profileName string) bool {
	return node.KeyDamaged(config.DefaultConfig(profileName))
}
