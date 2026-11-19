package main

import (
	"errors"
	"testing"
)

// UI-HIDE-1: the VPN and the wallet are hidden unless a flag in the user's config says otherwise.

func isolateConfig(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	for _, k := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME", "USERPROFILE"} {
		t.Setenv(k, d)
	}
	t.Setenv("ECHOFOG_FEATURES", "")
}

func TestFeaturesAreOffByDefault(t *testing.T) {
	isolateConfig(t)
	if got := NewApp().GetFeatures(); got.VPN || got.Wallet {
		t.Fatalf("features %+v, want both off", got)
	}
}

func TestFeaturesSurviveARestart(t *testing.T) {
	isolateConfig(t)
	if err := NewApp().SetFeatures(Features{VPN: true}); err != nil {
		t.Fatal(err)
	}
	got := NewApp().GetFeatures() // a new App reads the file
	if !got.VPN || got.Wallet {
		t.Fatalf("features %+v, want only the VPN on", got)
	}
}

func TestTheEnvironmentTurnsFeaturesOnForABuild(t *testing.T) {
	isolateConfig(t)
	t.Setenv("ECHOFOG_FEATURES", "vpn,wallet")
	if got := NewApp().GetFeatures(); !got.VPN || !got.Wallet {
		t.Fatalf("features %+v, want both on", got)
	}
}

func stubKill(t *testing.T, held bool, relErr error) (released *int) {
	t.Helper()
	n := new(int)
	oldH, oldR := killHeld, killRelease
	t.Cleanup(func() { killHeld, killRelease = oldH, oldR })
	killHeld = func() bool { return held && *n == 0 }
	killRelease = func() error { *n++; return relErr }
	return n
}

// A tester's old build left the kill switch holding the traffic: with the VPN hidden the start lets it go.
func TestAHeldKillSwitchIsReleasedAtStartWhenTheVPNIsHidden(t *testing.T) {
	isolateConfig(t)
	n := stubKill(t, true, nil)
	NewApp().applyFeatureSafety()
	if *n != 1 {
		t.Fatalf("released %d times, want 1", *n)
	}
}

func TestAHeldKillSwitchStaysWhenTheVPNIsShown(t *testing.T) {
	isolateConfig(t)
	a := NewApp()
	if err := a.SetFeatures(Features{VPN: true}); err != nil {
		t.Fatal(err)
	}
	n := stubKill(t, true, nil)
	a.applyFeatureSafety()
	if *n != 0 {
		t.Fatalf("released %d times with the VPN shown, want 0", *n)
	}
}

func TestNothingHeldNothingReleased(t *testing.T) {
	isolateConfig(t)
	n := stubKill(t, false, nil)
	NewApp().applyFeatureSafety()
	if *n != 0 {
		t.Fatalf("released %d times though nothing was held", *n)
	}
}

// If the release fails the start goes on: the banner of the login screen keeps its button.
func TestAFailedReleaseDoesNotStopTheStart(t *testing.T) {
	isolateConfig(t)
	stubKill(t, true, errors.New("no rights"))
	NewApp().applyFeatureSafety() // must return
}

func TestTheKillSwitchCannotBeTurnedOnWhileTheVPNIsHidden(t *testing.T) {
	isolateConfig(t)
	a := NewApp()
	if err := a.SetKillSwitch(true); !errors.Is(err, errFeatureOff) {
		t.Fatalf("error %v, want errFeatureOff", err)
	}
	if err := a.SetKillSwitch(false); errors.Is(err, errFeatureOff) {
		t.Fatalf("turning it off must stay possible, got %v", err)
	}
}
