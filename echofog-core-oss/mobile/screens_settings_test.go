package mobile

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/echofog/echofog-core/pkg/logging"
)

func startOne(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	startApp(t, dir, newAppCallbacks(), &xorStore{}, "")
	t.Cleanup(func() { _ = Stop() })
	return dir
}

// PHONE-SETTINGS-1: the storage screen and the report answer on a phone, and the knobs of a computer do not.
func TestTheStorageAndReportScreensAnswerOnAPhone(t *testing.T) {
	startOne(t)
	u := must[dto.StorageUsageDTO](t, "GetStorageUsage")
	if u.MediaLimit <= 0 || u.Total < 0 {
		t.Fatalf("usage = %+v", u)
	}
	must[any](t, "SetMediaLimit", int64(1<<30))
	must[any](t, "SetAutoDownload", int64(2<<20))
	u = must[dto.StorageUsageDTO](t, "GetStorageUsage")
	if u.MediaLimit != 1<<30 || u.AutoDownloadMax != 2<<20 {
		t.Fatalf("the choices were not kept: %+v", u)
	}
	must[dto.CacheClearedDTO](t, "ClearMediaCache")
	rep := must[v2api.ConnectionReport](t, "ConnectionReport")
	if rep.Text == "" || rep.Version == "" {
		t.Fatalf("report = %+v", rep)
	}
	// the socket knobs are a computer's: a save is refused in words, the read gives the plain values
	s := must[map[string]any](t, "GetSettings")
	if s["directSocket"] != false {
		t.Fatalf("settings = %v", s)
	}
	if _, err := page[any](t, "SetSettings", map[string]any{"directSocket": true}); err == nil {
		t.Fatal("a phone took the settings of a computer")
	}
}

// The log is the node's own, scrubbed: no address of anyone reaches the page or a file the user shares.
func TestTheLogIsOfThePhoneAndHasNoAddress(t *testing.T) {
	startOne(t)
	slog.Info("dialed", "addr", "203.0.113.7:4433")
	must[any](t, "LogUI", "error", "chat", "it broke", map[string]any{"where": "send"})
	text := must[string](t, "GetLogsText")
	if !strings.Contains(text, "dialed") || !strings.Contains(text, "it broke") {
		t.Fatalf("the log lacks the lines: %.300s", text)
	}
	if strings.Contains(text, "203.0.113.7") {
		t.Fatal("an address is in the log")
	}
	if got := must[[]logging.Entry](t, "GetLogs", 5); len(got) == 0 || len(got) > 5 {
		t.Fatalf("GetLogs(5) = %d entries", len(got))
	}
}

// What the host keeps or shares is put in a file by the core: the page names a kind and nothing else.
func TestTheHostIsGivenALogAndAReportToKeep(t *testing.T) {
	dir := startOne(t)
	slog.Info("a line for the file")
	stage := func(kind string) (string, error) {
		raw, _ := json.Marshal(map[string]string{"kind": kind})
		return Call("export_path", string(raw))
	}
	for kind, want := range map[string]string{"logs": "a line for the file", "report": ""} {
		out, err := stage(kind)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		var got struct {
			Path string `json:"path"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatal(err)
		}
		b, rerr := os.ReadFile(got.Path)
		if rerr != nil || len(b) == 0 || !strings.Contains(string(b), want) {
			t.Fatalf("%s: file %q: %v", kind, got.Path, rerr)
		}
		if filepath.Dir(got.Path) != filepath.Join(dir, "export") || !strings.HasPrefix(got.Name, "echofog-"+kind+"-") {
			t.Fatalf("%s: path %q name %q", kind, got.Path, got.Name)
		}
		// POSIX permission bits are not kept on Windows
		if st, _ := os.Stat(got.Path); runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
			t.Fatalf("%s: others may read it: %v", kind, st.Mode())
		}
	}
	for _, kind := range []string{"", "keys", "../x"} {
		if out, err := stage(kind); err == nil {
			t.Errorf("a file for kind %q: %s", kind, out)
		}
	}
	// the page cannot call it: a path is the host's
	if _, err := page[any](t, "export_path", map[string]string{"kind": "logs"}); err == nil {
		t.Fatal("the page can call the staging command")
	}
}
