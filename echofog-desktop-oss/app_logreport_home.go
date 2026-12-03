package main

import (
	"os"
	"path/filepath"
)

func homeDesktop() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = os.TempDir()
	}
	return filepath.Join(home, "Desktop")
}
