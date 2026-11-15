//go:build !android && !ios

package call

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The buffer of a stream is a desktop piece: the bridge that plays it exists only there. On a phone
// it would hold up to 200 MB for nobody, so the packages that make it are not even built.
func TestRewind_IsNotBuiltForMobile(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go tool")
	}
	for _, goos := range []string{"android", "ios"} {
		cmd := exec.Command(goBin, "list", "-deps", "-f", "{{.ImportPath}}", ".")
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH=arm64", "CGO_ENABLED=0", "GOWORK=off")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "go list for %s: %s", goos, out)
		deps := string(out)
		assert.False(t, strings.Contains(deps, "internal/services/call/rewind"), "%s: the ring is built", goos)
		assert.False(t, strings.Contains(deps, "bluenviron/mediacommon"), "%s: the MP4 writer is built", goos)
	}
}

// Without a playback bridge there is nobody to replay to or to cut a clip for: nothing is kept.
func TestRewind_NothingIsKeptWithoutASink(t *testing.T) {
	v := newRwViewer(t)
	v.room.rewind.mu.Lock()
	v.room.rewind.sink = nil
	v.room.rewind.mu.Unlock()
	v.send("s", 6*time.Second, 60)
	assert.Zero(t, v.cm.RewindState("s").Window.Bytes)
	_, err := v.cm.RewindStream("s", 3*time.Second)
	assert.ErrorIs(t, err, ErrNoWindow)
}
