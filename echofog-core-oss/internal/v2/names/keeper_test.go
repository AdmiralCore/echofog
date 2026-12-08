package names

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// fakeInvites hands out one link until it is revoked.
type fakeInvites struct {
	listens       bool // the node has a listener: it is not hidden
	link          string
	ends          time.Time
	made, revoked int
}

func (f *fakeInvites) Reach(context.Context) (string, time.Time, error) {
	f.made++
	return f.link, f.ends, nil
}

func (f *fakeInvites) Revoke(context.Context) error { f.revoked++; return nil }

func newKeeperWorld(t *testing.T) (*world, *fakeNet, *fakeInvites, *Keeper) {
	t.Helper()
	w, net, c := newClientWorld(t)
	account, err := identity.FromMnemonic(mnemonicA, "")
	require.NoError(t, err)
	inv := &fakeInvites{link: reachLink(t, account, w.now), ends: w.now.Add(20 * 24 * time.Hour)}
	k := NewKeeper(KeeperConfig{Client: c, Invites: inv, Hidden: func() bool { return !inv.listens }, Account: func(use func(*keys.Signer) error) error {
		return account.WithSigner(use)
	}})
	return w, net, inv, k
}

func TestKeeperRegistersWithTheSwitchOffUnlessAsked(t *testing.T) {
	w, _, inv, k := newKeeperWorld(t)
	ctx := context.Background()
	got, err := k.Claim(ctx, "Alice", false)
	require.NoError(t, err)
	require.Equal(t, "ok", got.Status)
	st := k.State()
	assert.Equal(t, "alice", st.Name)
	assert.False(t, st.Findable)
	assert.Equal(t, w.now.Unix(), st.Renewed.Unix())
	assert.Equal(t, w.now.Add(renameGap).Unix(), st.RenameFrom.Unix())
	assert.Nil(t, st.Pending)
	assert.Zero(t, inv.made, "no link is made for a name nobody can find")

	got, err = k.SetFindable(ctx, true)
	require.NoError(t, err)
	require.Equal(t, "ok", got.Status)
	assert.True(t, k.State().Findable)
	person, err := k.cfg.Client.Lookup(ctx, "alice")
	require.NoError(t, err)
	assert.Equal(t, inv.link, person.Reach)
}

// The link stops working when the user says so, whether the server hears of it or not.
func TestKeeperRevokesTheLinkAtOnceAndSendsTheWishLater(t *testing.T) {
	w, net, inv, k := newKeeperWorld(t)
	ctx := context.Background()
	_, err := k.Claim(ctx, "alice", true)
	require.NoError(t, err)

	net.down[w.device] = true
	got, err := k.SetFindable(ctx, false)
	require.NoError(t, err)
	assert.Equal(t, "unavailable", got.Status)
	assert.Equal(t, 1, inv.revoked)
	require.NotNil(t, k.State().Pending)

	net.down[w.device] = false
	w.pass(time.Hour)
	require.NoError(t, k.Tick(ctx))
	assert.Nil(t, k.State().Pending)
	assert.False(t, k.State().Findable)
}

func TestKeeperDropsARefusedWish(t *testing.T) {
	_, _, _, k := newKeeperWorld(t)
	got, err := k.Claim(context.Background(), "admin", false)
	require.NoError(t, err)
	assert.Equal(t, "reserved", got.Status)
	assert.Nil(t, k.State().Pending)
	assert.Empty(t, k.State().Name)
}

func TestKeeperRenewsByItself(t *testing.T) {
	w, net, _, k := newKeeperWorld(t)
	ctx := context.Background()
	_, err := k.Claim(ctx, "alice", false)
	require.NoError(t, err)
	sent := len(net.claims)
	w.pass(24 * time.Hour)
	require.NoError(t, k.Tick(ctx))
	require.Len(t, net.claims, sent, "nothing is due after a day")
	w.pass(renewAfter)
	require.NoError(t, k.Tick(ctx))
	require.Len(t, net.claims, sent+1)
	assert.Equal(t, w.now.Unix(), k.State().Renewed.Unix())
}

func TestKeeperRelease(t *testing.T) {
	_, _, inv, k := newKeeperWorld(t)
	ctx := context.Background()
	_, err := k.Claim(ctx, "alice", true)
	require.NoError(t, err)
	got, err := k.Release(ctx)
	require.NoError(t, err)
	assert.Equal(t, "ok", got.Status)
	assert.Empty(t, k.State().Name)
	assert.Equal(t, 1, inv.revoked)
}

// A name that waits in the queue is withdrawn at the server, not only forgotten here.
func TestKeeperReleaseOfAWaitingNameReachesTheServer(t *testing.T) {
	w, _, _, k := newKeeperWorld(t)
	ctx := context.Background()
	w.srv.cfg.QueueAfter = 1
	require.Equal(t, StatusOK, w.claim("first", "first").Status)
	got, err := k.Claim(ctx, "alice", true)
	require.NoError(t, err)
	require.Equal(t, "queued", got.Status)
	w.pass(time.Second)
	got, err = k.Release(ctx)
	require.NoError(t, err)
	require.Equal(t, "ok", got.Status)
	w.pass(2 * time.Hour)
	_, err = k.cfg.Client.Lookup(ctx, "alice")
	assert.ErrorIs(t, err, ErrNotFound)
	assert.Nil(t, k.State().Pending)
}

// Search is turned off for the name held at once, though a rename waits.
func TestKeeperTurnsTheHeldNameOffWhileARenameWaits(t *testing.T) {
	w, _, inv, k := newKeeperWorld(t)
	ctx := context.Background()
	got, err := k.Claim(ctx, "alice", true)
	require.NoError(t, err)
	require.Equal(t, "ok", got.Status)
	w.pass(renameGap + time.Hour)
	// the first link has run out by then
	account, err := identity.FromMnemonic(mnemonicA, "")
	require.NoError(t, err)
	inv.link = reachLink(t, account, w.now)
	w.srv.cfg.QueueAfter = 1
	require.Equal(t, StatusOK, w.claim("first", "first").Status)
	got, err = k.Claim(ctx, "alicia", true)
	require.NoError(t, err)
	require.Equal(t, "queued", got.Status)
	w.pass(time.Second)

	_, err = k.SetFindable(ctx, false)
	require.NoError(t, err)
	_, err = k.cfg.Client.Lookup(ctx, "alice")
	assert.ErrorIs(t, err, ErrNotFound)
	assert.False(t, k.State().Findable)
}

// A later wish does not drop the turning off the server has not heard of yet.
func TestKeeperKeepsTurningOffThroughAnotherWish(t *testing.T) {
	w, net, _, k := newKeeperWorld(t)
	ctx := context.Background()
	_, err := k.Claim(ctx, "alice", true)
	require.NoError(t, err)
	w.pass(renameGap + time.Hour)
	net.down[w.device] = true
	_, err = k.SetFindable(ctx, false)
	require.NoError(t, err)
	_, err = k.Claim(ctx, "alicia", false)
	require.NoError(t, err)
	net.down[w.device] = false
	w.srv.cfg.QueueAfter = 1
	require.Equal(t, StatusOK, w.claim("first", "first").Status)
	require.NoError(t, k.Tick(ctx))
	_, err = k.cfg.Client.Lookup(ctx, "alice")
	assert.ErrorIs(t, err, ErrNotFound)
	assert.False(t, k.State().Findable)
}

// A claim that waits is not forgotten because a later wish is refused or does not arrive: the app
// still knows of it and can withdraw it.
func TestKeeperDoesNotForgetAWaitingClaim(t *testing.T) {
	for _, later := range []string{"refused", "unheard"} {
		t.Run(later, func(t *testing.T) {
			w, net, _, k := newKeeperWorld(t)
			ctx := context.Background()
			w.srv.cfg.QueueAfter = 1
			require.Equal(t, StatusOK, w.claim("first", "first").Status)
			got, err := k.Claim(ctx, "alice", true)
			require.NoError(t, err)
			require.Equal(t, "queued", got.Status)
			w.pass(time.Second)

			if later == "refused" {
				got, err = k.Claim(ctx, "admin", true)
				require.NoError(t, err)
				require.Equal(t, "reserved", got.Status)
				require.NotNil(t, k.State().Pending)
				assert.Equal(t, "alice", k.State().Pending.Name)
			} else {
				net.down[w.device] = true
				_, err = k.Claim(ctx, "bobby", true)
				require.NoError(t, err)
				net.down[w.device] = false
			}
			w.pass(time.Second)
			got, err = k.Release(ctx)
			require.NoError(t, err)
			require.Equal(t, "ok", got.Status)
			w.pass(2 * time.Hour)
			_, err = k.cfg.Client.Lookup(ctx, "alice")
			assert.ErrorIs(t, err, ErrNotFound)
			assert.Nil(t, k.State().Pending)
		})
	}
}

// A name against the rules typed without a network does not get in the way of giving up the one held.
func TestKeeperDoesNotKeepABadName(t *testing.T) {
	w, net, _, k := newKeeperWorld(t)
	ctx := context.Background()
	_, err := k.Claim(ctx, "alice", true)
	require.NoError(t, err)
	w.pass(time.Second)
	net.down[w.device] = true
	got, err := k.Claim(ctx, "ab", true)
	require.NoError(t, err)
	assert.Equal(t, "bad-name", got.Status)
	assert.Nil(t, k.State().Pending)
	net.down[w.device] = false
	got, err = k.Release(ctx)
	require.NoError(t, err)
	assert.Equal(t, "ok", got.Status)
	assert.Empty(t, k.State().Name)
}

// names.md §3: by the link of a node with a listener its address could be learnt.
func TestKeeperRefusesSearchOnANodeThatIsNotHidden(t *testing.T) {
	_, _, inv, k := newKeeperWorld(t)
	ctx := context.Background()
	inv.listens = true

	out, err := k.Claim(ctx, "alice", true)
	if err != nil || out.Status != "names-needs-hidden" {
		t.Fatalf("claim: %+v, %v", out, err)
	}
	if st := k.State(); st.Name != "" || st.Pending != nil {
		t.Fatalf("the refused wish was kept: %+v", st)
	}
	if out, err = k.Claim(ctx, "alice", false); err != nil || out.Status != "ok" {
		t.Fatalf("a name without search: %+v, %v", out, err)
	}
	if out, err = k.SetFindable(ctx, true); err != nil || out.Status != "names-needs-hidden" {
		t.Fatalf("switch: %+v, %v", out, err)
	}
	if st := k.State(); st.Findable || st.Pending != nil {
		t.Fatalf("state: %+v", st)
	}
}

// A node that was hidden and got a listener leaves the search at the next tick, not at the renewal.
func TestKeeperLeavesSearchOnceTheNodeListens(t *testing.T) {
	_, _, inv, k := newKeeperWorld(t)
	ctx := context.Background()
	if out, err := k.Claim(ctx, "alice", true); err != nil || out.Status != "ok" {
		t.Fatalf("claim: %+v, %v", out, err)
	}
	inv.listens = true
	revoked := inv.revoked
	if err := k.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if st := k.State(); st.Findable || st.Pending != nil || inv.revoked == revoked {
		t.Fatalf("state: %+v, revoked %d", st, inv.revoked)
	}
}

// The same for a wish that was still waiting for a relay.
func TestKeeperDoesNotSendAWaitingSearchWishOnceTheNodeListens(t *testing.T) {
	w, net, inv, k := newKeeperWorld(t)
	ctx := context.Background()
	net.down[w.device] = true
	if _, err := k.Claim(ctx, "alice", true); err != nil {
		t.Fatal(err)
	}
	net.down[w.device], inv.listens = false, true
	w.pass(time.Hour)
	if err := k.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if st := k.State(); st.Name != "alice" || st.Findable || st.Pending != nil {
		t.Fatalf("state: %+v", st)
	}
}
