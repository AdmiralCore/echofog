package main

import (
	"log/slog"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// loadAnchorList reads the signed anchor list file the user names. The bytes are not trusted here.
func loadAnchorList(path string) ([]byte, error) { return nil, nil }

// applyAnchors gives the signed anchor lists of the build and of the settings to the node: the
// newest good one counts. A list that is not usable is reported and leaves the one in force.
func applyAnchors(h bootstrap.AnchorHost, release []keys.AKey, now time.Time, builtin []byte, path string, log *slog.Logger) {
}
