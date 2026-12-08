package node_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/pkg/node"
)

func newV2Profile(t *testing.T) oldProfile {
	t.Helper()
	cfg := protocol2(rememberProfile(t))
	n := node.NewNode(context.Background(), cfg, "register")
	defer n.Stop()
	_, err := n.Register([]byte(oldPassword), nil)
	require.NoError(t, err)
	return oldProfile{cfg: cfg}
}

// The key is damaged beyond opening only where nothing else of the profile can give it back.
func TestAKeyIsDamagedBeyondOpeningOnlyWithNothingElseToReadItFrom(t *testing.T) {
	p := newV2Profile(t)
	require.False(t, node.KeyDamaged(p.cfg), "a sound file")

	sound, err := os.ReadFile(efk(p.cfg))
	require.NoError(t, err)
	damage(t, efk(p.cfg))
	require.True(t, node.KeyDamaged(p.cfg))

	require.NoError(t, os.Remove(efk(p.cfg)))
	require.False(t, node.KeyDamaged(p.cfg), "no profile at all")
	require.NoError(t, os.WriteFile(efk(p.cfg), sound, 0o600))
	require.False(t, node.KeyDamaged(p.cfg))
}

// A file of a later version is not damage: a newer build reads it.
func TestAFileOfALaterVersionIsNotDamage(t *testing.T) {
	p := newV2Profile(t)
	data, err := os.ReadFile(efk(p.cfg))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(efk(p.cfg), resealed(data, 9), 0o600))
	require.False(t, node.KeyDamaged(p.cfg))
}

// A database that still holds the record gives the identity back, so the profile is not offered
// for removal without its password.
func TestAKeyTheDatabaseStillHoldsIsNotDamaged(t *testing.T) {
	p := newOldProfile(t)
	require.NoError(t, os.WriteFile(efk(p.cfg), []byte("EFI1 cut short"), 0o600))
	require.False(t, node.KeyDamaged(p.cfg))
}

// A warning about a record that is not taken over belongs to a login that succeeded, once: a
// mistyped password must not fill the log with it.
func TestTheRecordThatStaysIsWarnedAboutOnceALogin(t *testing.T) {
	p := newOldProfile(t)
	_, err := loggedIn(t, p.cfg, oldPassword)
	require.NoError(t, err)
	olderBuildSeals(t, p.cfg, "sealed with another password")

	var log bytes.Buffer
	n := node.NewNode(context.Background(), p.cfg, "warn")
	defer n.Stop()
	n.Logger = slog.New(slog.NewTextHandler(&log, nil))
	require.Error(t, n.Login([]byte("mistyped")))
	require.Error(t, n.Login([]byte("mistyped again")))
	require.NoError(t, n.Login([]byte(oldPassword)))
	require.Equal(t, 1, strings.Count(log.String(), "was not taken over"), log.String())
}

// resealed is data as another version would write it, checksum included.
func resealed(data []byte, version byte) []byte {
	out := bytes.Clone(data)
	out[4] = version
	sum := sha256.Sum256(out[:len(out)-sha256.Size])
	copy(out[len(out)-sha256.Size:], sum[:])
	return out
}
