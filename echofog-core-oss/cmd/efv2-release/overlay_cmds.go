package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/releasekeys"
)

// cmdBootstrapOverlay puts a signed entry list that lives outside the tree into a build: it writes
// a "go build -overlay" file that stands the list in for the empty source file
// (bootstrap-list.md section 6). The list must pass under the keys the build is to carry.
func cmdBootstrapOverlay(args []string, stdout io.Writer) error {
	fs := newFlags("bootstrap-overlay")
	list := fs.String("list", "", "signed list (bootstrap-sign)")
	keyList := fs.String("keys", "", "comma-separated list public keys of the build")
	core := fs.String("core", ".", "directory of the core module")
	out := fs.String("out", "", "overlay output file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := need(fs, "list", "keys", "out"); err != nil {
		return err
	}
	set, err := releasekeys.ParseSpec(*keyList)
	if err != nil {
		return fmt.Errorf("--keys: %w", err)
	}
	if len(set) == 0 || len(set) > bootstrap.MaxListKeys {
		return fmt.Errorf("--keys: 1 to %d list keys", bootstrap.MaxListKeys)
	}
	texts := make([]string, len(set))
	for i, k := range set {
		texts[i] = k.Text()
	}
	signed, err := filepath.Abs(*list)
	if err != nil {
		return err
	}
	info, err := os.Stat(signed)
	if err != nil {
		return err
	}
	if info.Size() > bootstrap.ListMaxBytes {
		return fmt.Errorf("the list is larger than %d bytes", bootstrap.ListMaxBytes)
	}
	raw, err := os.ReadFile(signed)
	if err != nil {
		return err
	}
	l, err := bootstrap.OpenList(raw, set, time.Now())
	if err != nil {
		return err
	}
	target, err := filepath.Abs(filepath.Join(*core, "internal", "v2", "bootstrap", "release", "list.bin"))
	if err != nil {
		return err
	}
	if _, err := os.Stat(target); err != nil {
		return errors.New("--core is not the core module: it has no embedded list file")
	}
	doc, err := json.Marshal(struct{ Replace map[string]string }{map[string]string{target: signed}})
	if err != nil {
		return err
	}
	if err := os.WriteFile(*out, doc, 0o644); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "overlay for the signed list seq %d, %d entries\nbuild: go build -overlay %s -ldflags \"-X github.com/echofog/echofog-core/internal/v2/bootstrap.listKeysSpec=%s\"\n",
		l.Seq, len(l.Entries), *out, strings.Join(texts, ","))
	return err
}
