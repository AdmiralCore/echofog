package servernode_test

import (
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/servernode"
)

// linkLine returns the only line of out that carries an EchoFog link.
func linkLine(t *testing.T, out string) string {
	t.Helper()
	var found []string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "echofog://join?") {
			found = append(found, line)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want exactly one link line, got %d:\n%s", len(found), out)
	}
	return found[0]
}

// TestStatusPlainKeepsTheLinkWhole: `v2 status --plain` has no frame and no wrapping, and its one
// link line is the whole link; `v2 link check` accepts it.
func TestStatusPlainKeepsTheLinkWhole(t *testing.T) {
	dir, _ := coverProfile(t)
	srv, _ := startServer(t, dir)
	code, out, errs := runCLI(nil, "status", "--data", dir, "--plain")
	if code != 0 {
		t.Fatalf("status --plain: %d %q", code, errs)
	}
	for _, frame := range []string{"─", "│", "╭", "╮", "╰", "╯"} {
		if strings.Contains(out, frame) {
			t.Fatalf("status --plain drew the frame %q:\n%s", frame, out)
		}
	}
	line := linkLine(t, out)
	link := line
	for _, prefix := range []string{"link:", "ссылка:"} {
		if strings.HasPrefix(link, prefix) {
			link = strings.TrimSpace(strings.TrimPrefix(link, prefix))
			break
		}
	}
	if link == "" || !strings.HasPrefix(link, "echofog://join?") {
		t.Fatalf("the link line is %q", line)
	}
	if want := srv.Status().PublicLink; link != want {
		t.Fatalf("the plain link is not the node's whole link:\n got %q\nwant %q", link, want)
	}
	code, check, errs := runCLI(nil, "link", "check", link)
	if code != 0 || !strings.Contains(check, "ok:") {
		t.Fatalf("link check: %d %q %q", code, check, errs)
	}
}

// TestLinkWithoutASubcommandPrintsOneLine: `v2 link` prints the node's join link as one line that
// `v2 link check` accepts.
func TestLinkWithoutASubcommandPrintsOneLine(t *testing.T) {
	dir, _ := coverProfile(t)
	srv, _ := startServer(t, dir)
	code, out, errs := runCLI(nil, "link", "--data", dir)
	if code != 0 {
		t.Fatalf("link: %d %q", code, errs)
	}
	lines := entryLines(t, out)
	if len(lines) != 1 {
		t.Fatalf("link printed %d lines:\n%s", len(lines), out)
	}
	if want := srv.Status().PublicLink; lines[0] != want {
		t.Fatalf("link %q, want %q", lines[0], want)
	}
	if code, check, _ := runCLI(nil, "link", "check", lines[0]); code != 0 || !strings.Contains(check, "ok:") {
		t.Fatalf("link check: %d %q", code, check)
	}
}

// TestPanelDoesNotDrawInsideTheLink: the long link is never wrapped into pieces with the panel's
// frame characters inside it.
func TestPanelDoesNotDrawInsideTheLink(t *testing.T) {
	dir, _ := coverProfile(t)
	srv, _ := startServer(t, dir)
	st := srv.Status()
	if st.PublicLink == "" {
		t.Fatal("the profile has no public link")
	}
	panel := servernode.RenderStatusPanel(st, nil, nil, "en", 60, true)
	if n := strings.Count(panel, st.PublicLink); n != 1 {
		t.Fatalf("the whole link appears %d times in the panel:\n%s", n, panel)
	}
	for _, line := range strings.Split(panel, "\n") {
		if !strings.Contains(line, st.PublicLink) {
			continue
		}
		for _, frame := range []string{"│", "╭", "╮", "╰", "╯"} {
			if strings.Contains(line, frame) {
				t.Fatalf("the frame %q stands inside the link line: %q", frame, line)
			}
		}
	}
}
