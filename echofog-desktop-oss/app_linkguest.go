package main

import (
	"errors"
	"log/slog"

	api "github.com/echofog/echofog-core/pkg/api/node"
	coreNode "github.com/echofog/echofog-core/pkg/node"
)

// The first-run screen "Sign in from another device" (MULTIDEVICE-2B-4). The computer has no account yet: a guest node runs for
// the linking, the main device writes the package to it, and a profile is made from the root in it (as Recover does from a phrase).

// LinkGuestDTO is what the screen shows while it waits.
type LinkGuestDTO struct {
	Code string `json:"code"`           // the six digits to compare, once the main device has answered
	Done bool   `json:"done"`           // the profile is made: the node can start
	Copy bool   `json:"copy,omitempty"` // the copy of the account came with the link (else: contacts and spaces come later)
}

// linkGuestState is the guest of the screen: one at a time.
type linkGuestState struct {
	g       *api.LinkGuest
	pass    []byte
	country string
	matched bool
}

func (s *linkGuestState) wipe() {
	for i := range s.pass {
		s.pass[i] = 0
	}
	s.g.Close()
	*s = linkGuestState{}
}

var errNoLinkGuest = errors.New("the link is not running: start it again")

// LinkGuestStart starts the guest and returns the text of the invitation (to show as a QR and to copy). appPassword is the
// password of the new profile; it stays in memory until the link ends. country is where the person says they are.
func (a *App) LinkGuestStart(appPassword, country string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeProfile == "" {
		return "", errors.New("please select a profile first")
	}
	if len(appPassword) < 8 {
		return "", errors.New("the password is too short")
	}
	a.linkGuest.wipe()
	g, text, err := api.StartLinkGuest(a.ctx, country)
	if err != nil {
		return "", err
	}
	a.linkGuest = linkGuestState{g: g, pass: []byte(appPassword), country: country}
	return text, nil
}

// LinkGuestMatched records what the person said about the two codes ("no" ends the link).
func (a *App) LinkGuestMatched(yes bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.linkGuest.g == nil {
		return errNoLinkGuest
	}
	if err := a.linkGuest.g.Matched(yes); err != nil {
		return err
	}
	if !yes {
		a.linkGuest.wipe()
		return nil
	}
	a.linkGuest.matched = true
	return nil
}

// LinkGuestState polls the link: the code once the main device answered, then, after the codes were confirmed, the package and
// the new profile.
func (a *App) LinkGuestState() (LinkGuestDTO, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := &a.linkGuest
	if s.g == nil {
		return LinkGuestDTO{}, errNoLinkGuest
	}
	code, err := s.g.Code()
	if err != nil {
		s.wipe()
		return LinkGuestDTO{}, err
	}
	out := LinkGuestDTO{Code: code}
	if !s.matched {
		return out, nil
	}
	pk, ok, err := s.g.Receive()
	if err != nil {
		s.wipe()
		return LinkGuestDTO{}, err
	}
	if !ok {
		return out, nil
	}
	cfg := api.GetConfiguredConfig(a.activeProfile)
	nd := coreNode.NewNode(a.ctx, cfg, "EchoFog-Node")
	napi := api.NewNodeApi(nd)
	err = napi.RecoverFromRoot(pk.Root, string(s.pass)) // wipes the root
	if err == nil {
		err = napi.SeedLinked(pk)
	}
	if err == nil {
		err = napi.SetCountry(s.country) // the profile starts where the guest was told it is
	}
	for i := range pk.Device {
		pk.Device[i] = 0
	}
	out.Copy = len(pk.Copy) > 0
	for i := range pk.Copy {
		pk.Copy[i] = 0
	}
	s.wipe()
	if err != nil {
		slog.Error("Linking a profile failed", "profile", a.activeProfile, "error", err)
		return LinkGuestDTO{}, err
	}
	a.api = napi
	slog.Info("Profile made from a device link", "profile", a.activeProfile)
	out.Done = true
	return out, nil
}

// LinkGuestCancel ends the link: the guest and its profile are gone.
func (a *App) LinkGuestCancel() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.linkGuest.wipe()
}
