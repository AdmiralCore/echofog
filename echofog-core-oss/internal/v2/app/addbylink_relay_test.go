package app_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/links"
)

// introLinks are links that take the introduction of a link: the contact can be written to over its queue.
type introLinks struct{ *fakeLinks }

func (introLinks) Introduce(string) error { return nil }

// A link whose owner only a relay could reach right now is added as one whose owner is away: the
// contact is saved, the request goes over the queue of the link later.
func TestAddingByALinkThatNeedsARelaySavesTheContact(t *testing.T) {
	for name, fail := range map[string]error{
		"need-relay":     carrier.ErrNeedRelay,
		"across borders": fmt.Errorf("dial: %w", carrier.ErrBorderNoCamouflage),
		"no answer":      links.ErrUnreachable,
	} {
		for _, introduced := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, introduced %v", name, introduced), func(t *testing.T) {
				r := newRig(t, app.ModePublic)
				r.ln.redeemErr = fail
				var l app.Links = r.ln
				if introduced {
					l = introLinks{r.ln}
				}
				a, err := app.New(app.Config{Runtime: r.rt, Links: l, Store: r.kv, Clock: clock{}, Self: nid(1), Mode: app.ModePublic, Version: "0.3.0"})
				if err != nil {
					t.Fatalf("New: %v", err)
				}
				c, err := a.AddByLink(context.Background(), inviteURL)
				cs, _ := a.Contacts()
				if introduced && (err != nil || c.Node == "" || len(cs) != 1) {
					t.Fatalf("not saved: %+v, %v", cs, err)
				}
				if !introduced && (!errors.Is(err, fail) || len(cs) != 0) {
					t.Fatalf("without a queue there is nothing to write to later: %+v, %v", cs, err)
				}
			})
		}
	}
}
