package v2api

import (
	"os/exec"
	"strings"
	"testing"
)

// v2api is what a phone links too: it must not pull in the desktop facade, the protocol-1 node or the
// protocol-1 transport (platforms.md, android-client §2.3).
const module = "github.com/echofog/echofog-core"

func TestTheBoundaryOfThePackage(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Skipf("go list: %v: %s", err, out)
	}
	forbidden := []string{
		module + "/pkg/node",
		module + "/pkg/api/node",
		module + "/internal/p2p",
		module + "/internal/proto",
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, bad := range forbidden {
			if dep == bad || strings.HasPrefix(dep, bad+"/") {
				t.Errorf("v2api depends on %s", dep)
			}
		}
	}
}
