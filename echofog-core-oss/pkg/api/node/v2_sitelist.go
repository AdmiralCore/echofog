package node

import (
	"context"
	"net/http"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/clock"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// siteListEvery is how often the signed entry list of the site is asked for again.
const siteListEvery = 24 * time.Hour

// v2ListKeys are the keys the signed entry list is trusted under (bootstrap-list.md section 3).
func (n *NodeApi) v2ListKeys() []keys.AKey {
	if len(n.v2h.ListKeys) > 0 {
		return n.v2h.ListKeys
	}
	return bootstrap.ListKeys
}

// v2Anonymous reports the anonymous mode of the profile.
func (n *NodeApi) v2Anonymous() bool {
	p := savedSettings(n.node.Cfg)
	if p.AnonSet {
		return p.Anonymous != ""
	}
	return n.node.Cfg.Network.Anonymous != ""
}

// startSiteList asks the site and its mirrors for a newer signed entry list: once at the start,
// beside everything else, then daily (bootstrap-list.md section 4). Without list keys, in anonymous
// mode or with no route the lookups of the app may take, nothing is asked.
func (n *NodeApi) startSiteList(s *v2Stack) {
	if s.boot == nil || len(n.v2ListKeys()) == 0 || n.v2Anonymous() {
		return
	}
	sites := bootstrap.DefaultSites()
	if len(n.v2h.ListSites) > 0 {
		sites = n.v2h.ListSites
	}
	var hc *http.Client
	if n.v2h.ListHTTP != nil {
		hc = n.v2h.ListHTTP()
	} else if proxy, allowed := n.clockProxy(); allowed {
		hc = clock.NewHTTPClient(proxy, ownHTTPTimeout)
	}
	if hc == nil {
		return
	}
	ctx, boot, keep, log := s.ctx, s.boot, s.keep, n.Logger
	if ctx == nil {
		ctx = context.Background()
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		t := time.NewTicker(siteListEvery)
		defer t.Stop()
		for {
			if idx, err := bootstrap.Fetch(ctx, hc, sites, boot.Offer); err == nil {
				log.Info("v2 bootstrap: signed list updated from the site", "site", idx, "seq", boot.Seq())
				if keep != nil {
					keep.DialNow(ctx)
				}
			} else if ctx.Err() == nil {
				log.Debug("v2 bootstrap: no newer list from the sites")
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}
