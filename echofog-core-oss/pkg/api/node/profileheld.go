package node

import (
	"path/filepath"

	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/node"
)

// ProfileHeld reports whether a running process still has a database of the profile open: a run that is closing, for
// one. Opening the profile then fails.
func ProfileHeld(profileName string) bool {
	db := GetConfiguredConfig(profileName).Storage.DatabasePath
	return node.DirHeld(db) || node.DirHeld(store.Path(filepath.Dir(db)))
}
