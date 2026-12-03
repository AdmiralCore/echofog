package node

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const linkedLine = "noise3://203.0.113.7:443?mask=" + bootMask + "&device=" + bootDev

// bootstrap-list.md section 5: joining by a link with n= keeps the node, marked "from a link", and
// one call removes it.
func TestV2LinkEntryNodeIsKeptAndShown(t *testing.T) {
	a, b := newV2Pair(t)
	st, err := a.api.GetAccessStatus()
	require.NoError(t, err)
	_, err = b.api.JoinInvite(objects.WithEntryNode(st.Link, linkedLine))
	require.NoError(t, err)
	bs, err := b.api.GetBootstrapNodes()
	require.NoError(t, err)
	require.Len(t, bs.Custom, 1)
	assert.True(t, bs.Custom[0].FromLink, "marked as from a link")
	assert.True(t, bs.Custom[0].Enabled)
	assert.Equal(t, linkedLine, bs.Custom[0].Link)
	require.NoError(t, b.api.RemoveBootstrapNode(linkedLine))
	bs, err = b.api.GetBootstrapNodes()
	require.NoError(t, err)
	assert.Empty(t, bs.Custom)
}

// bootstrap-list.md section 5: the user's own entries stay in the profile, a new link carries none.
func TestV2LinkCarriesNoOwnEntry(t *testing.T) {
	a, _ := newV2Pair(t)
	require.NoError(t, a.api.AddBootstrapNode(linkedLine))
	st, err := a.api.GetAccessStatus()
	require.NoError(t, err)
	l, err := objects.ParseLink(st.Link)
	require.NoError(t, err)
	assert.Empty(t, l.Node)
}

// bootstrap-list.md section 4: the list of the site is applied after the start.
func TestV2SiteListIsFetched(t *testing.T) {
	signer := listSigner(t, 7)
	raw, err := bootstrap.SealList(signer, 42, uint64(time.Now().Add(24*time.Hour).Unix()), linkedLine+"\n")
	require.NoError(t, err)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(raw) }))
	t.Cleanup(srv.Close)

	p := newV2Peer(t, "sitelist")
	p.api.v2h.ListKeys = []keys.AKey{signer.Public()}
	p.api.v2h.ListSites = []string{srv.URL + "/entries.bin"}
	p.api.v2h.ListHTTP = func() *http.Client { return srv.Client() }
	p.start()
	eventually(t, "the list of the site is applied", func() bool {
		st, err := p.api.GetBootstrapNodes()
		return err == nil && st.Seq == 42 && len(st.BuiltIn) == 1
	})
	// and a new link of this node carries its entry
	st, err := p.api.GetAccessStatus()
	require.NoError(t, err)
	l, err := objects.ParseLink(st.Link)
	require.NoError(t, err)
	assert.Equal(t, linkedLine, l.Node)
}
