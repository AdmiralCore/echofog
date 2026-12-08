//go:build !android && !ios

// Package mobilecheck holds build checks that only make sense on a host toolchain.
package mobilecheck

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// androidPackages are the packages whose Android build is checked. The system TUN helper must not reach a
// cgo-enabled Android build: it needs os/exec and tun2socks. The media bridge of calls is the real one, with pion
// (AD8 lifted for it, E19-CALL-CORE-1); what pion pulls must not reach into other packages by linkname.
var androidPackages = []string{
	"./internal/services/call/bridge",
	"./internal/network/tunmode",
}

var forbiddenAndroidDeps = []string{
	"github.com/xjasonlyu/tun2socks/v2",
	"os/exec",
}

// knownLinknames are the linknames into other packages that the Android build had before the bridge and that the
// linker of Go takes with its check on. A new one is a decision, not an update of this list in passing: without it
// the build needs -checklinkname=0, which takes the check off the whole binary.
var knownLinknames = map[string][]string{
	"golang.org/x/sys/unix":                         {"runtime.getAuxv", "syscall.prlimit", "runtime.vgetrandom"},
	"golang.org/x/sys/cpu":                          {"runtime.getAuxv"},
	"golang.org/x/net/internal/socket":              {"syscall.getsockopt", "syscall.setsockopt"},
	"github.com/dgraph-io/ristretto/v2/z":           {"runtime.nanotime", "runtime.cputicks", "runtime.memhash", "runtime.fastrand", "runtime.memclrNoHeapPointers"},
	"github.com/apernet/quic-go/internal/handshake": {"crypto/tls.aeadAESGCMTLS13"},
}

func TestAndroidBuildPullsNoDesktopOnlyCode(t *testing.T) {
	root := moduleRoot(t)
	for _, pkg := range androidPackages {
		deps := goListDeps(t, root, pkg)
		for _, bad := range forbiddenAndroidDeps {
			if hasLine(deps, bad) {
				t.Errorf("%s: an Android build pulls %s", pkg, bad)
			}
		}
	}
}

func TestAndroidBuildHasTheRealMediaBridge(t *testing.T) {
	deps := goListDeps(t, moduleRoot(t), "./mobile")
	if !hasLine(deps, "github.com/pion/webrtc/v4") {
		t.Error("the phone's build has no media bridge")
	}
}

func TestAndroidDependenciesPullNothingByLinkname(t *testing.T) {
	root := moduleRoot(t)
	files := goList(t, root, "-deps", "-f", `{{if not .Standard}}{{$p := .}}{{range .GoFiles}}{{$p.ImportPath}}|{{$p.Dir}}|{{.}}{{"\n"}}{{end}}{{range .CgoFiles}}{{$p.ImportPath}}|{{$p.Dir}}|{{.}}{{"\n"}}{{end}}{{end}}`, "./mobile", "./internal/services/call/bridge")
	read := 0
	for _, line := range files {
		part := strings.Split(strings.TrimSpace(line), "|")
		if len(part) != 3 {
			continue
		}
		src, err := os.ReadFile(filepath.Join(part[1], part[2]))
		if err != nil {
			t.Fatal(err)
		}
		read++
		for _, code := range strings.Split(string(src), "\n") {
			f := strings.Fields(code)
			if len(f) == 3 && f[0] == "//go:linkname" && !slices.Contains(knownLinknames[part[0]], f[2]) {
				t.Errorf("%s (%s) reaches %s by linkname", part[0], part[2], f[2])
			}
		}
	}
	if read < 100 {
		t.Fatalf("only %d files of the Android build were read", read)
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

func goListDeps(t *testing.T, root, pkg string) []string {
	t.Helper()
	return goList(t, root, "-deps", pkg)
}

func goList(t *testing.T, root string, args ...string) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", append([]string{"list"}, args...)...)
	cmd.Dir = root
	cmd.Env = androidEnv()
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			out = exit.Stderr
		}
		t.Fatalf("go list %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.Split(string(out), "\n")
}

// androidEnv keeps the host environment but pins the cross-build settings, so the test
// does not inherit GOOS/GOARCH from an outer cross-compilation run.
func androidEnv() []string {
	const pinned = "GOOS GOARCH CGO_ENABLED GOWORK GOFLAGS GO111MODULE"
	drop := map[string]bool{}
	for _, k := range strings.Fields(pinned) {
		drop[k] = true
	}
	env := make([]string, 0, len(os.Environ())+5)
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if drop[k] {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"GOOS=android",
		"GOARCH=arm64",
		"CGO_ENABLED=1",
		"GOWORK=off",
		"GOFLAGS=-buildvcs=false",
	)
}

func hasLine(lines []string, want string) bool {
	for _, line := range lines {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}
