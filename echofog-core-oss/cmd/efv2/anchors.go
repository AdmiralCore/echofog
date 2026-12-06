package main

import (
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// loadAnchorList reads the signed anchor list file the user names. The bytes are not trusted here:
// bootstrap.ApplyAnchorLists checks the release signature, the term and the seq.
func loadAnchorList(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("anchor list: %w", err)
	}
	if info.Size() > bootstrap.ListMaxBytes {
		return nil, fmt.Errorf("anchor list: larger than %d bytes", bootstrap.ListMaxBytes)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("anchor list: %w", err)
	}
	return raw, nil
}

// applyAnchors gives the signed anchor lists of the build and of the settings to the node, as the
// window does: the newest good one counts. A list that is not usable is reported and leaves the one
// in force. No address or key reaches the log.
func applyAnchors(h bootstrap.AnchorHost, release []keys.AKey, now time.Time, builtin []byte, path string, log *slog.Logger) {
	var configured []byte
	var errs []error
	if path != "" {
		raw, err := loadAnchorList(path)
		if err != nil {
			errs = append(errs, err)
		}
		configured = raw
	}
	if err := bootstrap.ApplyAnchorLists(h, release, now, builtin, configured); err != nil {
		errs = append(errs, err)
	}
	for _, err := range errs {
		if log != nil {
			log.Warn("anchors: a list is not usable", "err", err)
		}
	}
}
