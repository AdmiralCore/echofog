package node

import (
	"os"
	"path/filepath"
)

// SEC-REST-1. Clips cut from a stream and booth pictures are files the person has not decided to keep yet. They are
// written into the profile's own folder, not the system's shared temporary one, and removed when the node stops and
// when it starts (what a crash left). A file the person exports to the download folder is their own choice and stays.

// privateTemp is the folder of one kind ("clips", "booth") inside the profile's temporary folder, or a folder in the
// system's temporary one when the node has no profile folder (a test, a node without storage).
func (n *NodeApi) privateTemp(kind string) string {
	if root := n.privateTempRoot(); root != "" {
		return filepath.Join(root, kind)
	}
	return filepath.Join(os.TempDir(), "echofog-"+kind)
}

func (n *NodeApi) privateTempRoot() string {
	if n == nil || n.node == nil || n.node.Cfg == nil || n.node.Cfg.Storage.DatabasePath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(n.node.Cfg.Storage.DatabasePath), "tmp")
}

// clearPrivateTemp removes the profile's temporary folder with everything in it.
func (n *NodeApi) clearPrivateTemp() {
	if root := n.privateTempRoot(); root != "" {
		_ = os.RemoveAll(root)
	}
}

// purgeLegacyTemp removes what builds before SEC-REST-1 left in the system's temporary folder.
func purgeLegacyTemp() {
	for _, d := range []string{"echofog-clips", "echofog-booth"} {
		_ = os.RemoveAll(filepath.Join(os.TempDir(), d))
	}
}
