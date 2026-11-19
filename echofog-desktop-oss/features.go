package main

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	api "github.com/echofog/echofog-core/pkg/api/node"
)

// UI-HIDE-1. The VPN section (exits, whole-computer mode, kill switch) and the wallet section are hidden: the product leads
// with the messenger. Nothing is removed. One switch per part, kept in the user's config of this computer (not in the
// profile, so the login screen can know it), off by default. ECHOFOG_FEATURES=vpn,wallet turns parts on for a build or a
// tester; the same switch is in Settings > Advanced.

// Features says which of the hidden parts of the app are shown.
type Features struct {
	VPN    bool `json:"vpn"`
	Wallet bool `json:"wallet"`
}

var errFeatureOff = errors.New("this feature is switched off")

// Seams of the kill switch, so a test can stand in for the helper.
var (
	killHeld    = api.KillSwitchHeld
	killRelease = api.ReleaseKillSwitch
)

var featuresMu sync.Mutex

func featuresFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "EchoFog", "features.json")
}

func readFeatures() Features {
	var f Features
	if b, err := os.ReadFile(featuresFile()); err == nil {
		_ = json.Unmarshal(b, &f)
	}
	for _, w := range strings.Split(os.Getenv("ECHOFOG_FEATURES"), ",") {
		switch strings.ToLower(strings.TrimSpace(w)) {
		case "vpn":
			f.VPN = true
		case "wallet":
			f.Wallet = true
		}
	}
	return f
}

// GetFeatures tells which hidden parts are shown. It works before login.
func (a *App) GetFeatures() Features {
	featuresMu.Lock()
	defer featuresMu.Unlock()
	return readFeatures()
}

// SetFeatures shows or hides the VPN and the wallet. Hiding the VPN also lets go of what it holds: a user must not be left
// with a kill switch and no button for it.
func (a *App) SetFeatures(f Features) error {
	featuresMu.Lock()
	before := readFeatures()
	b, err := json.Marshal(f)
	if err == nil {
		path := featuresFile()
		if err = os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
			tmp := path + ".tmp"
			if err = os.WriteFile(tmp, b, 0o600); err == nil {
				err = os.Rename(tmp, path)
			}
		}
	}
	featuresMu.Unlock()
	if err != nil {
		return err
	}
	if before.VPN && !f.VPN {
		a.letGoOfTheVPN()
	}
	return nil
}

// letGoOfTheVPN stops the proxy and the kill switch of the running node, and a kill switch left held by an earlier run.
func (a *App) letGoOfTheVPN() {
	if n := a.getAPI(); n != nil {
		if err := n.SetKillSwitch(false); err != nil {
			slog.Warn("features: the kill switch could not be turned off", "err", err)
		}
		if err := n.StopVPN(); err != nil {
			slog.Warn("features: the VPN could not be stopped", "err", err)
		}
	}
	a.applyFeatureSafety()
}

// applyFeatureSafety runs at the start: with the VPN hidden, a kill switch that an earlier run (an old tester build) left
// holding the computer's traffic is released, and the log says so. If the release fails the start goes on and the banner
// of the login screen keeps its button.
func (a *App) applyFeatureSafety() {
	if a.GetFeatures().VPN || !killHeld() {
		return
	}
	slog.Info("features: the VPN is hidden, releasing a kill switch left from an earlier run")
	if err := killRelease(); err != nil {
		slog.Warn("features: the kill switch could not be released, the login screen offers the button", "err", err)
	}
}
