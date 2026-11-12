package node

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

// quickMsg is the app layer of a group whose quick link is asked for again and again: the one
// invitation it makes is remembered, as the log remembers it.
type quickMsg struct {
	v2Messenger
	mu   sync.Mutex
	list []app.GroupInvite
	made int
	fail error
}

func (q *quickMsg) GroupInvites(string) ([]app.GroupInvite, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]app.GroupInvite(nil), q.list...), nil
}

func (q *quickMsg) GroupInviteCreate(_ context.Context, _ string, s app.InviteSpec) (app.GroupInvite, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.fail != nil {
		return app.GroupInvite{}, q.fail
	}
	q.made++
	inv := app.GroupInvite{Nonce: fmt.Sprintf("q%d", q.made), Label: s.Label, Exp: time.Now().Add(s.TTL).Unix(),
		Uses: s.Uses, Link: fmt.Sprintf("echofog-group:2:q%d", q.made)}
	q.list = append(q.list, inv)
	return inv, nil
}

func (q *quickMsg) created() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.made
}

func (q *quickMsg) expireSoon() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.list[0].Exp = time.Now().Add(time.Hour).Unix()
}

func newQuickApi(t *testing.T) (*NodeApi, *quickMsg) {
	t.Helper()
	api := newFacadeNode(t, config.ProtocolV2)
	q := &quickMsg{}
	api.AttachV2Messenger(q)
	return api, q
}

func TestTheQuickLinkIsOneInvitationForEveryRead(t *testing.T) {
	api, q := newQuickApi(t)
	first, err := api.GetGroupInvite(groupID)
	require.NoError(t, err)
	require.NotEmpty(t, first)
	for i := 0; i < 10; i++ {
		link, err := api.GetGroupInvite(groupID)
		require.NoError(t, err)
		require.Equal(t, first, link, "read %d of the same invitation", i+2)
	}
	require.Equal(t, 1, q.created(), "the getter made another invitation while one was in place")
	require.Equal(t, "quick", q.list[0].Label)
}

func TestTheQuickLinkIsMadeOnceUnderParallelReads(t *testing.T) {
	api, q := newQuickApi(t)
	var wg sync.WaitGroup
	links := make([]string, 12)
	errs := make([]error, len(links))
	for i := range links {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			links[i], errs[i] = api.GetGroupInvite(groupID)
		}(i)
	}
	wg.Wait()
	for i := range errs {
		require.NoError(t, errs[i])
		require.Equal(t, links[0], links[i], "every reader gets the same link")
	}
	require.Equal(t, 1, q.created(), "two parallel reads made two invitations")
}

func TestTheQuickLinkIsRenewedOnlyADayBeforeItsEnd(t *testing.T) {
	api, q := newQuickApi(t)
	old, err := api.GetGroupInvite(groupID)
	require.NoError(t, err)
	q.expireSoon()
	next, err := api.GetGroupInvite(groupID)
	require.NoError(t, err)
	require.NotEqual(t, old, next, "a link that ends within a day gives way to the next one")
	again, err := api.GetGroupInvite(groupID)
	require.NoError(t, err)
	require.Equal(t, next, again)
	require.Equal(t, 2, q.created())
}

func TestTheQuickLinkIgnoresTheOtherInvitations(t *testing.T) {
	api, q := newQuickApi(t)
	q.list = append(q.list, app.GroupInvite{Nonce: "x", Exp: time.Now().Add(7 * 24 * time.Hour).Unix(),
		Link: "echofog-group:2:x"})
	link, err := api.GetGroupInvite(groupID)
	require.NoError(t, err)
	require.NotEqual(t, "echofog-group:2:x", link)
	require.Equal(t, 1, q.created(), "an invitation with another note is not the quick one")
}

func TestTheCeilingIsExplainedToTheUI(t *testing.T) {
	api, q := newQuickApi(t)
	q.fail = app.ErrTooManyInvites
	_, err := api.GetGroupInvite(groupID)
	require.EqualError(t, err, "В группе уже 20 действующих приглашений: отзовите лишние")

	_, err = api.GroupInviteCreate(groupID, GroupInviteSpec{Hours: 24})
	require.EqualError(t, err, "В группе уже 20 действующих приглашений: отзовите лишние")
}
