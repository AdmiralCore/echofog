package v2api

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/retry"
	"github.com/stretchr/testify/require"
)

// clients1000 are keepers of one entry node, each with a fake network and link of its own.
func clients1000(t *testing.T, now *time.Time) (ks []*Keeper, probes []*fakeProbe, links []*fakeLink) {
	t.Helper()
	for range 1000 {
		probe, link := &fakeProbe{fp: "wifi", up: true}, &fakeLink{}
		k := newKeeperForTest(probe, link, func() time.Time { return *now })
		k.cfg.returnSpread = retry.Spread
		ks, probes, links = append(ks, k), append(probes, probe), append(links, link)
	}
	return ks, probes, links
}

// stepFor steps every keeper each 100 ms and gives how many clients had dialed after the first second
// and after the whole span.
func stepFor(ks []*Keeper, links []*fakeLink, now *time.Time, before []int) (first, all int) {
	start := *now
	count := func() (n int) {
		for i, l := range links {
			if l.dialsDone() > before[i] {
				n++
			}
		}
		return n
	}
	for ; now.Sub(start) <= 2*time.Second; *now = now.Add(100 * time.Millisecond) {
		for _, k := range ks {
			k.step(context.Background(), *now)
		}
		if now.Sub(start) == time.Second {
			first = count()
		}
	}
	return first, count()
}

func dialsSoFar(links []*fakeLink) (n []int) {
	for _, l := range links {
		n = append(n, l.dialsDone())
	}
	return n
}

// The network of every client comes back at one instant: their dials to the entry node do not.
func TestClientsOfAnEntryDoNotAllDialInTheFirstSecond(t *testing.T) {
	for name, back := range map[string]func(k *Keeper, p *fakeProbe){
		"the probe sees it":    func(_ *Keeper, p *fakeProbe) { p.up = true },
		"the platform says it": func(k *Keeper, p *fakeProbe) { p.up = true; _ = k.NetworkChanged(context.Background()) },
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Unix(1_700_000_000, 0)
			ks, probes, links := clients1000(t, &now)
			for i, k := range ks {
				probes[i].up = false
				k.step(context.Background(), now)
			}
			now = now.Add(time.Minute)
			before := dialsSoFar(links)
			for i, k := range ks {
				back(k, probes[i])
			}
			first, all := stepFor(ks, links, &now, before)
			require.Less(t, first, 700, "dials in the first second")
			require.Equal(t, 1000, all, "and every client has dialed within two")
		})
	}
}

// The entry node restarts: the sessions that lasted end together, the dials after them do not.
func TestTheEndOfALongSessionIsNotDialedByAllAtOnce(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	ks, _, links := clients1000(t, &now)
	ends := make([]chan struct{}, len(ks))
	live := true
	for i, k := range ks {
		ends[i] = make(chan struct{})
		end := ends[i]
		k.cfg.entrySession = func() (<-chan struct{}, bool, bool) { return end, live, true }
		k.step(context.Background(), now)
	}
	now = now.Add(time.Hour)
	live = false
	first, all := stepFor(ks, links, &now, dialsSoFar(links))
	require.Less(t, first, 700, "dials in the first second")
	require.Equal(t, 1000, all)
}

// An entry of the user backed off to two minutes is tried within two seconds of the return, and its
// pauses are drawn apart.
func TestEntryPausesStartOverAfterAReturnAndAreDrawnApart(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	f := &fakeListed{start: now, now: &now, answer: func(int) bool { return false }}
	var r entryRetrier
	pass(&r, f, "line", 20*time.Minute)
	n := len(f.dials)
	r.returned(now, func(time.Duration) time.Duration { return time.Second })
	pass(&r, f, "line", now.Sub(f.start)+2*time.Second)
	require.Greater(t, len(f.dials), n, "tried right after the return")

	r = entryRetrier{jitter: func(d time.Duration) time.Duration { return d / 2 }}
	g := &fakeListed{start: now, now: &now, answer: func(int) bool { return false }}
	pass(&r, g, "line", 5*time.Second)
	require.Equal(t, time.Second, g.dials[0], "the first pause of two seconds, drawn to one")
}

// The platform says the network changed while the probe sees nothing new: the dials of its clients are
// still not made at one instant.
func TestAReportOfThePlatformAloneIsNotDialedByAllAtOnce(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	ks, _, links := clients1000(t, &now)
	for _, k := range ks {
		k.step(context.Background(), now)
	}
	now = now.Add(time.Hour)
	before := dialsSoFar(links)
	for _, k := range ks {
		require.NoError(t, k.NetworkChanged(context.Background()))
	}
	first, all := stepFor(ks, links, &now, before)
	require.Less(t, first, 700, "dials in the first second")
	require.Equal(t, 1000, all)
}
