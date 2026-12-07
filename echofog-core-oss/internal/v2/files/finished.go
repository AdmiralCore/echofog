package files

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/echofog/echofog-core/internal/services/filexfer"
)

// Finished finds the file a download of offer ended with before its end was written down: Commit renames the
// proven part file into place, and a process killed right after leaves no part file and the file under the offered
// name (or "name (k)"). Only a file whose bytes give the offered root counts; skip leaves out the paths that belong
// to something else. A part file means the download has not ended.
func Finished(dir string, offer Offer, skip func(path string) bool) (string, bool) {
	if offer.validateGeometry() != nil {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(dir, partName(offer))); !errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	name := filexfer.SafeName(offer.Name)
	stem, ext := name, ""
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		stem, ext = name[:i], name[i:]
	}
	for k := 0; k < 1000; k++ {
		cand := name
		if k > 0 {
			cand = stem + " (" + strconv.Itoa(k) + ")" + ext
		}
		p := filepath.Join(dir, cand)
		fi, err := os.Lstat(p)
		if err != nil {
			return "", false // Commit takes the first free name: nothing lies beyond a gap
		}
		if filepath.Dir(p) != filepath.Clean(dir) || !fi.Mode().IsRegular() || fi.Size() != int64(offer.Size) || skip != nil && skip(p) {
			continue
		}
		if !hasRoot(p, offer) {
			continue
		}
		markFromInternet(p) // the kill may have come before the mark
		for _, e := range []string{".bits", ".leaves"} {
			_ = os.Remove(filepath.Join(dir, strings.TrimSuffix(partName(offer), ".part")+e))
		}
		return p, true
	}
	return "", false
}

func hasRoot(path string, offer Offer) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	tree, err := filexfer.HashFile(f, int64(offer.Size))
	return err == nil && [32]byte(tree.Root()) == offer.Root
}
