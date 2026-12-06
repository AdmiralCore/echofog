package v2api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/stretchr/testify/require"
)

// fakeListed is an entry of the user whose dials the test answers.
type fakeListed struct {
	live   bool
	answer func(n int) bool
	dials  []time.Duration
	start  time.Time
	now    *time.Time
}

func (f *fakeListed) target(key string) retryTarget {
	return retryTarget{
		key:  key,
		live: func() bool { return f.live },
		dial: func(context.Context) bool {
			f.dials = append(f.dials, f.now.Sub(f.start))
			ok := f.answer(len(f.dials))
			if ok {
				f.live = true
			}
			return ok
		},
	}
}

// pass runs the retrier once a second for the given span.
func pass(r *entryRetrier, f *fakeListed, key string, span time.Duration) {
	for ; f.now.Sub(f.start) <= span; *f.now = f.now.Add(time.Second) {
		r.retryTargets(context.Background(), *f.now, []retryTarget{f.target(key)})
	}
}

// The first try of an entry was refused: the next one comes on its own and gets a session within
// five seconds of the entry being seen without one.
func TestEntryRefusedOnceIsDialedAgainAtOnce(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	f := &fakeListed{start: now, now: &now, answer: func(n int) bool { return n >= 1 }}
	var r entryRetrier
	pass(&r, f, "line", 10*time.Second)
	require.NotEmpty(t, f.dials)
	require.LessOrEqual(t, f.dials[0], 5*time.Second)
	require.True(t, f.live)
	require.Len(t, f.dials, 1, "no dial once there is a session")
}

// An entry that never answers is dialed by the pauses, never more often, and is never given up.
func TestEntryWithoutAnswerIsDialedByThePauses(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	f := &fakeListed{start: now, now: &now, answer: func(int) bool { return false }}
	var r entryRetrier
	pass(&r, f, "line", 20*time.Minute)
	want := []time.Duration{2, 7, 22, 52, 112, 232, 352}
	require.GreaterOrEqual(t, len(f.dials), len(want))
	for i, w := range want {
		require.Equal(t, w*time.Second, f.dials[i], "dials %v", f.dials)
	}
	for i := 1; i < len(f.dials); i++ {
		require.GreaterOrEqual(t, f.dials[i]-f.dials[i-1], 2*time.Second)
	}
	last := f.dials[len(f.dials)-1] - f.dials[len(f.dials)-2]
	require.Equal(t, 2*time.Minute, last, "steady pace after the pauses")
}

// An entry that has a session is not dialed, and one taken off the list is forgotten.
func TestEntryWithASessionIsLeftAlone(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	f := &fakeListed{start: now, now: &now, live: true, answer: func(int) bool { return true }}
	var r entryRetrier
	pass(&r, f, "line", 30*time.Second)
	require.Empty(t, f.dials)
	f.live = false
	r.retryTargets(context.Background(), now, []retryTarget{f.target("line")})
	require.Contains(t, r.st, "line")
	r.retryTargets(context.Background(), now, nil)
	require.Empty(t, r.st)
}

// While the node has a session the keeper still asks for the entries without one; with no network
// or a suspended app it does not.
func TestKeeperRetriesListedEntriesWhileConnected(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "eth", up: true}
	link := &fakeLink{}
	link.setSessions(1)
	k := newKeeperForTest(probe, link, func() time.Time { return now })
	calls := 0
	k.cfg.retryEntries = func(context.Context, time.Time) { calls++ }
	k.cfg.syncDial = true
	k.step(ctx, now)
	require.Equal(t, 1, calls)
	probe.up = false
	k.step(ctx, now.Add(time.Second))
	require.Equal(t, 1, calls, "no network, no dial")
}

// The list the retry is built from: a line that names a device is a target, a bare address is not,
// and a line taken off the list is gone.
func TestListedTargetsFollowTheEntryList(t *testing.T) {
	mask := strings.Repeat("ab", 32)
	dev := strings.Repeat("cd", 32)
	device := "noise3://203.0.113.5:8443?mask=" + mask + "&device=" + dev
	bare := "noise3://203.0.113.6:8443?mask=" + mask
	boot := bootstrap.OpenManager(bootstrap.ManagerConfig{Now: time.Now})
	_, err := boot.AddCustom(device)
	require.NoError(t, err)
	_, err = boot.AddCustom(bare)
	require.NoError(t, err)

	var dialed []string
	live := func([32]byte) bool { return false }
	dial := func(_ context.Context, e bootstrap.Entry) bool { dialed = append(dialed, e.Line); return true }
	targets := listedTargets(boot, live, dial)
	require.Len(t, targets, 1, "the bare address names no device")
	require.True(t, targets[0].dial(context.Background()))
	require.Equal(t, []string{device}, dialed)

	require.NoError(t, boot.RemoveCustom(device))
	require.Empty(t, listedTargets(boot, live, dial))
}
