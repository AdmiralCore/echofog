package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"

	api "github.com/echofog/echofog-core/pkg/api/node"
)

// A profile whose key file is damaged has no password that opens it, so its removal is confirmed by
// typing its name instead.

// errKeyDamaged refuses a deletion by password; it is not a wrong password and is not counted.
var errKeyDamaged = errors.New("the key file is damaged")

// ProfileKeyDamaged tells the window to offer the removal instead of asking the password.
func (a *App) ProfileKeyDamaged(profileName string) bool {
	a.mu.RLock()
	svc := a.profileService
	a.mu.RUnlock()
	return svc != nil && svc.ValidateProfileName(profileName) == nil && api.ProfileKeyDamaged(profileName)
}

// DeleteDamagedProfile removes a profile that nothing can open any more. The method is callable
// from the WebView and takes no password, so the damage is checked here, whatever the page says.
func (a *App) DeleteDamagedProfile(profileName string, typedName string) error {
	// held to the end: a login must not open the profile between the check and the removal
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.profileService == nil {
		return errors.New("profile service unavailable")
	}
	dir, err := a.profileService.GetProfileDir(profileName)
	if err != nil {
		return err
	}
	if typedName != profileName {
		return errors.New("type the name of the profile to delete it")
	}
	if a.api != nil && a.activeProfile == profileName {
		return errors.New("the profile is open")
	}
	if !api.ProfileKeyDamaged(profileName) {
		return errors.New("the key file is not damaged: delete the profile with its password")
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("failed to delete profile %q: %w", profileName, err)
	}
	slog.Info("Deleted a profile with a damaged key file", "profile", profileName)
	if a.activeProfile == profileName {
		a.activeProfile = ""
	}
	return nil
}
