package node

import (
	"context"
	"strings"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// ExitLinkDTO is the link to this computer's exit, as the sharing card hands it out (T10.9,
// EXIT-SHARE-1). Link is what VPNStart takes; Web is the https form for messengers, when there is
// one; Until is the end of the open access (unix seconds), 0 when it is closed.
type ExitLinkDTO struct {
	Link  string `json:"link"`
	Web   string `json:"web"`
	Until int64  `json:"until"`
}

// exitLinkDTO keeps the link exactly as the core gave it: one line, with the https form filled from
// the built-in join page when the core has no page host of its own. Both the card and the copy take
// the link from here, so they can never show different strings.
func exitLinkDTO(info app.ExitInfo) ExitLinkDTO {
	link := strings.TrimSpace(info.Link)
	web := strings.TrimSpace(info.Web)
	if web == "" && link != "" {
		web = objects.WebLink(objects.DefaultJoinPage, link)
	}
	return ExitLinkDTO{Link: link, Web: web, Until: info.Until}
}

// GetExitLink returns the link to the running exit. A sharing that is off has no link.
func (n *NodeApi) GetExitLink() (ExitLinkDTO, error) {
	e, ok := n.sharingExit()
	if !ok {
		return ExitLinkDTO{}, ErrV2NotBuilt
	}
	ctx, cancel := context.WithTimeout(context.Background(), exitWait)
	defer cancel()
	info, err := e.ExitLink(ctx)
	if err != nil {
		return ExitLinkDTO{}, v2Err(err)
	}
	return exitLinkDTO(info), nil
}

// SharingNewLink closes the open access and reissues the exit card: the old link stops being the one
// handed out, and the streams the open access admitted are closed. The sharing stays on; the owner
// opens a new window for the new link.
func (n *NodeApi) SharingNewLink() (ExitLinkDTO, error) {
	e, ok := n.sharingExit()
	if !ok {
		return ExitLinkDTO{}, ErrV2NotBuilt
	}
	st := e.ExitStatus()
	if !st.Enabled {
		return ExitLinkDTO{}, v2Err(app.ErrExitNotOn)
	}
	if err := e.ExitRevokeAny(); err != nil {
		return ExitLinkDTO{}, v2Err(err)
	}
	if err := e.ExitDisable(); err != nil {
		return ExitLinkDTO{}, v2Err(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), exitWait)
	defer cancel()
	info, err := e.ExitEnable(ctx, app.ExitSettings{MaxMbps: st.MaxMbps})
	if err != nil {
		return ExitLinkDTO{}, v2Err(err)
	}
	return exitLinkDTO(info), nil
}
