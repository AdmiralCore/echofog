package v2api

import (
	"encoding/hex"
	"errors"
	"strings"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/convsync"
)

// AsContact runs do with the node ID arg stands for: the node ID itself, or, when the app has no such
// contact, the node of the account key of that name (the argument of v1 was the key).
func AsContact(arg string, do func(node string) error) error {
	err := do(arg)
	if !errors.Is(err, app.ErrNoContact) {
		return err
	}
	raw, derr := hex.DecodeString(strings.TrimSpace(arg))
	if derr != nil || len(raw) != 32 {
		return err
	}
	n := convsync.NodeOf([32]byte(raw))
	return do(hex.EncodeToString(n[:]))
}
