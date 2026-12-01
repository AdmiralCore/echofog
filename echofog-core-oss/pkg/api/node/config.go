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

// appProtocol is the protocol of an app profile that chose none: 2. Protocol 1 is out of date and
// is taken only when asked for: saved in the settings, ECHOFOG_PROTOCOL=1 or the launch flag.
// config.DefaultConfig keeps its own default: the v1 server and its tools build on it.
func appProtocol() int {
	if strings.TrimSpace(os.Getenv("ECHOFOG_PROTOCOL")) == "1" {
		return config.ProtocolV1
	}
	return config.ProtocolV2
}

// GetConfiguredConfig is what the desktop passes to pkg/node.NewNode: the defaults plus the
// settings saved for the profile, including protocol. Reading them here means the node is built
// already knowing whether it may start the v1 network; NewNodeApi applies the same file again.
func GetConfiguredConfig(profileName string) *config.AppConfig {
	cfg := config.DefaultConfig(profileName)
	cfg.Protocol = appProtocol()
	loadPersistedSettings(cfg)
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
