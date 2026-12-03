package main

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	reportKey  = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
	reportCard = "CiQIARIg3q2-7wECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8gISIj"
)

var reportSecrets = []string{
	"203.0.113.7", "2001:db8::17", reportKey, reportCard, "s3cr3t-invite", "alice", "Алиса Петрова",
	"relay.example.net", "AAAAC3NzaC1lZDI1NTE5AAAAIJq0m0Zp3sXkq1cQdV6uG7Rj2yHn8fTt5LbWvEaPo9xY",
}

const reportLines = `time=1 level=info msg=dial addr=203.0.113.7:4001 six=[2001:db8::17]:443
time=2 msg=link url=echofog://join?v=2&card=` + reportCard + `&s=s3cr3t-invite
time=3 msg=page url=https://example.org/join#card=` + reportCard + `
time=4 msg=bare card=` + reportCard + `
time=5 msg=open path=C:\Users\alice\AppData\Local\EchoFog\profiles\work
time=6 msg=open path="C:\Users\Алиса Петрова\Desktop\a.txt"
time=7 msg=id ` + reportKey + `
time=8 msg=dns host=relay.example.net:8443
time=9 msg=blob AAAAC3NzaC1lZDI1NTE5AAAAIJq0m0Zp3sXkq1cQdV6uG7Rj2yHn8fTt5LbWvEaPo9xY
panic at echofog-core/internal/v2/node/dial.go:239 session=1
`

func readZip(t *testing.T, path string) map[string]string {
	t.Helper()
	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("open %q: %v", path, err)
	}
	defer r.Close()
	out := map[string]string{}
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = string(b)
	}
	return out
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDevReportHoldsOnlyTheLogs(t *testing.T) {
	logs, dest := t.TempDir(), t.TempDir()
	for _, n := range []string{"echofog.log", "echofog.log.1", "crash.log"} {
		writeFile(t, filepath.Join(logs, n), n+" line\n")
	}
	for _, n := range []string{"link-handoff", "identity.key", "crash.seen", "profiles/work/data.db", "echofog.log.2"} {
		writeFile(t, filepath.Join(logs, n), "secret "+n)
	}
	path, err := buildDevReport(dest, logs, "EchoFog 0.0.0 test\n", time.Date(2026, 12, 3, 15, 4, 5, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dest, "echofog-dev-report-2026-12-03-150405.zip"); path != want {
		t.Fatalf("path %q, want %q", path, want)
	}
	got := readZip(t, path)
	var names []string
	for n := range got {
		names = append(names, n)
	}
	sort.Strings(names)
	if strings.Join(names, " ") != "build.txt crash.log echofog.log echofog.log.1" {
		t.Fatalf("files %v", names)
	}
	if got["build.txt"] != "EchoFog 0.0.0 test\n" || got["echofog.log"] != "echofog.log line\n" {
		t.Fatalf("content %q %q", got["build.txt"], got["echofog.log"])
	}
}

func TestDevReportWithoutLogsStillNamesTheBuild(t *testing.T) {
	path, err := buildDevReport(t.TempDir(), t.TempDir(), "v\n", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got := readZip(t, path); len(got) != 1 || got["build.txt"] != "v\n" {
		t.Fatalf("files %v", got)
	}
}

func TestDevReportCarriesNoAddressKeyLinkOrName(t *testing.T) {
	logs := t.TempDir()
	for _, n := range []string{"echofog.log", "echofog.log.1", "crash.log"} {
		writeFile(t, filepath.Join(logs, n), reportLines)
	}
	path, err := buildDevReport(t.TempDir(), logs, "v\n", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := readZip(t, path)
	for _, n := range []string{"echofog.log", "echofog.log.1", "crash.log"} {
		for _, s := range reportSecrets {
			if strings.Contains(got[n], s) {
				t.Errorf("%s still holds %q:\n%s", n, s, got[n])
			}
		}
		// what a developer needs stays
		for _, keep := range []string{"msg=dial", "dial.go:239", "session=1", ":4001"} {
			if !strings.Contains(got[n], keep) {
				t.Errorf("%s lost %q", n, keep)
			}
		}
	}
}

// Only the end of a big log goes in, and it starts at a whole line: half a line could be the value of a "card=" whose
// name was cut off.
func TestDevReportTakesTheTailFromALineStart(t *testing.T) {
	logs := t.TempDir()
	filler := strings.Repeat("old line\n", 1000)
	secretLine := "card=" + strings.Repeat("Q", 30) + "\n"
	last := strings.Repeat("new line\n", (devReportTail-10)/9)
	writeFile(t, filepath.Join(logs, "echofog.log"), filler+secretLine+last)
	path, err := buildDevReport(t.TempDir(), logs, "v\n", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := readZip(t, path)["echofog.log"]
	if len(got) > devReportTail || !strings.HasPrefix(got, "new line\n") || strings.Contains(got, "QQQ") {
		t.Fatalf("%d bytes, starts %q", len(got), got[:min(len(got), 40)])
	}
}

func TestDevReportGoesToTheDesktop(t *testing.T) {
	dir := desktopDir()
	if !filepath.IsAbs(dir) {
		t.Fatalf("desktop dir %q", dir)
	}
}
