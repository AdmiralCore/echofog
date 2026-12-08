package node

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/dto"
)

type previewApp struct {
	contactAddApp
	info app.LinkInfo
}

func (s *previewApp) Preview(string) (app.LinkInfo, error) { return s.info, nil }

func TestV2ParseInviteSaysWhoseTheLinkIs(t *testing.T) {
	for _, server := range []bool{false, true} {
		api := newFacadeNode(t, 2)
		api.AttachV2(&previewApp{info: app.LinkInfo{Kind: "invitation", Node: "n1", Server: server}})
		got, err := api.ParseInvite(testContactLink)
		require.NoError(t, err)
		require.Equal(t, server, got.Server)
		require.True(t, got.Private)
	}
}

// A contact link of protocol 1 is named for what it is: an old link, with the way to a new one.
func TestV2NewContactCallsAnOldLinkOld(t *testing.T) {
	st := &contactAddApp{}
	err := newContactAPI(t, st).NewContact(dto.ContactDTO{PubKey: "fogcontact1:eyJuIjoiQSIsImsiOiJhYiJ9", Alias: "Аня"})
	require.Error(t, err)
	require.Equal(t, "Это ссылка старой версии. Попросите у контакта новую ссылку: «Мой контакт» → «Скопировать ссылку»", err.Error())
	require.Empty(t, st.added)
}
