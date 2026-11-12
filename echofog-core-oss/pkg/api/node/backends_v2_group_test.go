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
// invitation it makes is remembered, as the log remembers it. Which invitation counts as the quick
// link is the app's business (app.GroupQuickLink); this fake only says whether one is there.
type quickMsg struct {
	v2Messenger
	mu    sync.Mutex
	quick app.GroupInvite
	has   bool
	made  int
	fail  error
}

// GroupInvites lists nothing: the getter takes the quick link from the app, it does not look for
// it in the list of the invitations itself.
func (q *quickMsg) GroupInvites(string) ([]app.GroupInvite, error) {
	return nil, nil
}

func (q *quickMsg) GroupQuickLink(string) (string, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.fail != nil {
		return "", false, q.fail
	}
	if !q.has {
		return "", false, nil
	}
	return q.quick.Link, true, nil
}

func (q *quickMsg) GroupInviteCreate(_ context.Context, _ string, s app.InviteSpec) (app.GroupInvite, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.fail != nil {
		return app.GroupInvite{}, q.fail
	}
	q.made++
	q.quick = app.GroupInvite{Nonce: fmt.Sprintf("q%d", q.made), Label: s.Label, Exp: time.Now().Add(s.TTL).Unix(),
		Uses: s.Uses, Link: fmt.Sprintf("echofog-group:2:q%d", q.made)}
	q.has = true
	return q.quick, nil
}

func (q *quickMsg) created() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.made
}

// expireSoon says the quick link is within a day of its end: the app shows none, the next one takes over.
func (q *quickMsg) expireSoon() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.has = false
}

// GroupAddMember and GroupSnapshotExport answer with the ceiling: at twenty active invitations the
// app refuses either, and the facade must show its words, not the generic refusal.
func (q *quickMsg) GroupAddMember(context.Context, string, string) error {
	return app.ErrTooManyInvites
}

func (q *quickMsg) GroupSnapshotExport(context.Context, string, string, string) error {
	return app.ErrTooManyInvites
}

// ceilingText is what the panel says at the ceiling of the active invitations.
func ceilingText() string {
	return fmt.Sprintf("В группе уже %d действующих приглашений: отзовите лишние", app.MaxActiveInvites)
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
	for i := 0; i < 20; i++ {
		link, err := api.GetGroupInvite(groupID)
		require.NoError(t, err)
		require.Equal(t, first, link, "read %d of the same invitation", i+2)
	}
	require.Equal(t, 1, q.created(), "the getter made another invitation while one was in place")
	require.Equal(t, app.QuickInviteLabel, q.quick.Label)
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

func TestTheCeilingIsExplainedToTheUI(t *testing.T) {
	api, q := newQuickApi(t)
	q.fail = app.ErrTooManyInvites
	_, err := api.GetGroupInvite(groupID)
	require.EqualError(t, err, ceilingText())

	_, err = api.GroupInviteCreate(groupID, GroupInviteSpec{Hours: 24})
	require.EqualError(t, err, ceilingText())
}

func TestTheCeilingAtAddingAMemberIsExplained(t *testing.T) {
	api, _ := newQuickApi(t)
	err := api.AddGroupMember(groupID, "any")
	require.EqualError(t, err, ceilingText())
}

func TestTheCeilingAtTheGroupFileIsExplained(t *testing.T) {
	api, _ := newQuickApi(t)
	err := api.GroupSnapshotExport(groupID, "team.fogzip", "пароль123")
	require.EqualError(t, err, ceilingText())
}
