package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// linkDial bounds the dial of the entry node of a link.
const linkDial = 10 * time.Second

// openEntryList is the entry list of a profile besides the file the user names: the signed list of
// the build and the nodes from redeemed links (bootstrap-list.md section 1).
func openEntryList(a *app, builtin []byte, listKeys []keys.AKey, log *slog.Logger) *bootstrap.Manager {
	return bootstrap.OpenManager(bootstrap.ManagerConfig{
		Builtin: builtin, Keys: listKeys, KV: a.store.Store("v2/bootstrap"), Now: a.clock.Now, Log: log,
	})
}

// useLinkLine keeps the entry line of a link being redeemed and dials it when it is new. The line
// never reaches the log.
func useLinkLine(ctx context.Context, a *app, m *bootstrap.Manager, line string, log *slog.Logger) {
	en, added, err := m.AddFromLink(line)
	if err != nil {
		if log != nil {
			log.Info("bootstrap: the entry node of a link was not kept")
		}
		return
	}
	if !added || a.rt == nil {
		return
	}
	dctx, cancel := context.WithTimeout(ctx, linkDial)
	defer cancel()
	bootstrap.New(a.rt, []bootstrap.Entry{en}, a.clock.Now).Run(dctx)
}

// loadBootstrapFile reads and parses a bootstrap list (T5.5), the file the user names.
func loadBootstrapFile(path string, now time.Time) ([]bootstrap.Entry, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("bootstrap list: %w", err)
	}
	if info.Size() > bootstrap.MaxListBytes {
		return nil, fmt.Errorf("bootstrap list: larger than %d bytes", bootstrap.MaxListBytes)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("bootstrap list: %w", err)
	}
	entries, err := bootstrap.Parse(string(raw), now)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errors.New("bootstrap list: no entries")
	}
	return entries, nil
}

// runBootstrap dials the list once through the running node and logs the outcome. It never logs
// addresses or cards.
func runBootstrap(ctx context.Context, a *app, entries []bootstrap.Entry, log *slog.Logger) bootstrap.Report {
	rep := bootstrap.New(a.rt, entries, a.clock.Now).Run(ctx)
	log.Info("bootstrap finished", "entries", len(entries), "joined", rep.Joined,
		"candidates", len(rep.Candidates), "failed", rep.Failed)
	return rep
}
