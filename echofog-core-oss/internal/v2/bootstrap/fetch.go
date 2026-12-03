package bootstrap

import (
	"context"
	"net/http"

	"github.com/echofog/echofog-core/internal/v2/keys"
)

// DefaultSites are the places of the signed list, in the order to try.
func DefaultSites() []string { return nil }

// BuildListKeys are the list keys compiled into the build.
func BuildListKeys() []keys.AKey { return nil }

// Fetch asks the sites in order and offers the first answer that is accepted.
func Fetch(ctx context.Context, hc *http.Client, sites []string, offer func([]byte) error) (int, error) {
	return 0, nil
}
