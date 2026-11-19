package main

// UI-HIDE-1 stub (red commit): everything stays visible, nothing is released. The real code follows.

import "errors"

// Features says which hidden parts of the app are shown.
type Features struct {
	VPN    bool `json:"vpn"`
	Wallet bool `json:"wallet"`
}

var errFeatureOff = errors.New("this feature is switched off")

// Seams of the kill switch, so a test can stand in for the helper.
var (
	killHeld    = func() bool { return false }
	killRelease = func() error { return nil }
)

func (a *App) GetFeatures() Features        { return Features{VPN: true, Wallet: true} }
func (a *App) SetFeatures(f Features) error { return nil }
func (a *App) applyFeatureSafety()          {}
