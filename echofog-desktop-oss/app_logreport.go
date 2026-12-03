package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/pkg/logging"
)

// The report for the developer: a zip on the desktop with the end of the app's logs and the build. Nothing else goes in
// (no profile, no key, no hand-off file), and what is in is scrubbed again: addresses, links, keys, names in paths.

const devReportTail = 5 << 20

var devReportFiles = []string{"echofog.log", "echofog.log.1", "crash.log"}

var (
	reportLink    = regexp.MustCompile(`(?i)echofog://[^\s"']+`)
	reportParam   = regexp.MustCompile(`(?i)\b(card|invite|secret|token|password|passphrase)=("[^"]*"|[^\s&"']+)`)
	reportFrag    = regexp.MustCompile(`(?i)(https?://[^\s"'#]+)#[^\s"']+`)
	reportURLHost = regexp.MustCompile(`(?i)(https?://)[^/\s"'#?:\[]+`)
	reportHost    = regexp.MustCompile(`(?i)\b((?:[a-z0-9-]+\.)+[a-z]{2,}):(\d{2,5})\b`)
	reportLookup  = regexp.MustCompile(`\b(lookup )[^\s:"]+`)
	reportUser    = regexp.MustCompile(`(?im)([\\/]+(?:users|home)[\\/]+)[^\\/"\r\n]+?([\\/"]|\r?$)`)
	reportProfile = regexp.MustCompile(`(?im)([\\/]+profiles[\\/]+)[^\\/"\r\n]+?([\\/"]|\r?$)`)
	reportBlob    = regexp.MustCompile(`[A-Za-z0-9+_-]{40,}={0,2}|[A-Za-z0-9+/]{43}=`)
)

// sourceFile says that "name.ext:123" is a place in the code, not a host and a port.
func sourceFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".go", ".s", ".js", ".mjs", ".svelte", ".c", ".h":
		return true
	}
	return false
}

// scrubReport takes out of a log text what names a person, a device or a place on the network.
func scrubReport(s string) string {
	s = reportLink.ReplaceAllString(s, "echofog://[link]")
	s = reportParam.ReplaceAllString(s, "${1}=[hidden]")
	s = reportFrag.ReplaceAllString(s, "${1}#[hidden]")
	s = reportURLHost.ReplaceAllString(s, "${1}[host]")
	s = reportHost.ReplaceAllStringFunc(s, func(m string) string {
		i := strings.LastIndexByte(m, ':')
		if sourceFile(m[:i]) {
			return m
		}
		return "[host]" + m[i:]
	})
	s = reportLookup.ReplaceAllString(s, "${1}[host]")
	s = reportUser.ReplaceAllString(s, "${1}<user>${2}")
	s = reportProfile.ReplaceAllString(s, "${1}<profile>${2}")
	s = logging.Scrub(s) // the log's own rule: IP addresses and long IDs
	return reportBlob.ReplaceAllString(s, "[data]")
}

// logTail reads the last devReportTail bytes of a file, from the start of a line: half a line could be the value of a
// "card=" whose name was cut off.
func logTail(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	cut := st.Size() > devReportTail
	if cut {
		if _, err := f.Seek(st.Size()-devReportTail, io.SeekStart); err != nil {
			return nil, err
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, devReportTail))
	if err != nil {
		return nil, err
	}
	if cut {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			return nil, nil
		}
		b = b[i+1:]
	}
	return b, nil
}

// buildDevReport writes the zip into destDir and returns its path.
func buildDevReport(destDir, logDir, info string, now time.Time) (path string, err error) {
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", err
	}
	path = filepath.Join(destDir, fmt.Sprintf("echofog-dev-report-%s.zip", now.Format("2006-01-02-150405")))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	z := zip.NewWriter(f)
	defer func() {
		err = errors.Join(err, z.Close(), f.Close())
		if err != nil {
			_ = os.Remove(path)
			path = ""
		}
	}()
	add := func(name, text string) error {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: now})
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, text)
		return err
	}
	if err := add("build.txt", info); err != nil {
		return path, err
	}
	for _, name := range devReportFiles {
		b, err := logTail(filepath.Join(logDir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return path, err
		}
		if err := add(name, scrubReport(string(b))); err != nil {
			return path, err
		}
	}
	return path, nil
}

// the last report built in this run: the window asks to show it and never names a path itself
var (
	devReportMu   sync.Mutex
	devReportLast string
)

// OpenLogFolder opens the folder of the app's logs.
func (a *App) OpenLogFolder() error {
	return openWithSystem(filepath.Dir(logging.DefaultFilePath()), false)
}

// BuildDevReport puts the report for the developer on the desktop and returns its path. Nothing is sent.
func (a *App) BuildDevReport() (string, error) {
	info := fmt.Sprintf("EchoFog %s\n%s/%s\n%s\n", version, runtime.GOOS, runtime.GOARCH, runtime.Version())
	path, err := buildDevReport(desktopDir(), filepath.Dir(logging.DefaultFilePath()), info, time.Now())
	if err != nil {
		return "", err
	}
	devReportMu.Lock()
	devReportLast = path
	devReportMu.Unlock()
	return path, nil
}

// ShowDevReport opens the folder of the last report with the file selected.
func (a *App) ShowDevReport() error {
	devReportMu.Lock()
	path := devReportLast
	devReportMu.Unlock()
	if path == "" {
		return errors.New("no report yet")
	}
	return openWithSystem(path, true)
}
