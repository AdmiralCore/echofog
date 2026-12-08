package node

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/stretchr/testify/require"
)

// contactAddApp records what NewContact asks of the app layer.
type contactAddApp struct {
	stubV2App
	addErr  error
	added   []string
	renamed [][2]string
}

func (s *contactAddApp) AddByLink(_ context.Context, text string) (app.Contact, error) {
	s.added = append(s.added, text)
	if s.addErr != nil {
		return app.Contact{}, s.addErr
	}
	return app.Contact{Node: "n1", Alias: "Контакт n1"}, nil
}

func (s *contactAddApp) SetAlias(node, alias string) error {
	s.renamed = append(s.renamed, [2]string{node, alias})
	return nil
}

const testContactLink = "echofog://join?v=2&card=AbCd_EfGh"

func newContactAPI(t *testing.T, st *contactAddApp) *NodeApi {
	t.Helper()
	api := newFacadeNode(t, config.ProtocolV2)
	api.AttachV2(st)
	return api
}

func TestV2NewContactFollowsALinkAndNamesTheContact(t *testing.T) {
	st := &contactAddApp{}
	api := newContactAPI(t, st)

	require.NoError(t, api.NewContact(dto.ContactDTO{PubKey: "  " + testContactLink + "\n", Alias: " Аня "}))
	require.Len(t, st.added, 1)
	require.Equal(t, testContactLink, strings.TrimSpace(st.added[0]), "the card is base64: its case must not change")
	require.Equal(t, [][2]string{{"n1", "Аня"}}, st.renamed)
}

func TestV2NewContactWithoutANameKeepsTheDefaultOne(t *testing.T) {
	st := &contactAddApp{}
	api := newContactAPI(t, st)

	require.NoError(t, api.NewContact(dto.ContactDTO{PubKey: testContactLink}))
	require.Len(t, st.added, 1)
	require.Empty(t, st.renamed)
}

func TestV2NewContactRefusesABareKeyAndAsksForALink(t *testing.T) {
	key := strings.Repeat("ab", 32)
	for name, text := range map[string]string{
		"key":            key,
		"key upper case": strings.ToUpper(key),
		"v1 contact":     "fogcontact1:eyJuIjoiQSIsImsiOiJhYiJ9",
	} {
		st := &contactAddApp{}
		err := newContactAPI(t, st).NewContact(dto.ContactDTO{PubKey: text, Alias: "Аня"})
		require.Error(t, err, name)
		require.NotErrorIs(t, err, ErrV2NotBuilt, name)
		require.Contains(t, err.Error(), "Попросите у контакта новую ссылку", name)
		require.Empty(t, st.added, name+": nothing is dialed")
	}
}

func TestV2NewContactRefusesGarbageInRussian(t *testing.T) {
	for name, text := range map[string]string{"empty": "", "words": "hello there", "short hex": "abcd", "web page": "https://example.org/x"} {
		st := &contactAddApp{}
		err := newContactAPI(t, st).NewContact(dto.ContactDTO{PeerID: "c", PubKey: text, Alias: "Аня"})
		require.Error(t, err, name)
		require.NotErrorIs(t, err, ErrV2NotBuilt, name)
		require.Contains(t, err.Error(), "не ссылка EchoFog", name)
		require.Empty(t, st.added, name)
	}
}

func TestV2NewContactChecksTheNameBeforeDialing(t *testing.T) {
	st := &contactAddApp{}
	err := newContactAPI(t, st).NewContact(dto.ContactDTO{PubKey: testContactLink, Alias: strings.Repeat("я", 65)})
	require.Error(t, err)
	require.Contains(t, err.Error(), "Имя должно быть")
	require.Empty(t, st.added, "a refused name must not leave a saved contact behind")
}

func TestV2NewContactHidesTheInternalsOfAFailedJoin(t *testing.T) {
	st := &contactAddApp{addErr: errors.New("dial 203.0.113.9:443: refused")}
	err := newContactAPI(t, st).NewContact(dto.ContactDTO{PubKey: testContactLink, Alias: "Аня"})
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrV2NotBuilt)
	require.NotContains(t, err.Error(), "203.0.113")
	require.Regexp(t, `[а-я]`, err.Error())
	require.Empty(t, st.renamed)
}

// Two real runtimes: the contact added by the link of the other node is in the list under the given
// name, can be renamed and deleted; the bare key of that node is refused and saves nothing.
func TestV2NewContactBetweenTwoNodes(t *testing.T) {
	a, b := newV2Pair(t)
	st, err := b.api.GetAccessStatus()
	require.NoError(t, err)
	require.NotEmpty(t, st.Link, "a public node has a standing contact link")
	bNode := b.wantNode()

	pub, err := hex.DecodeString(b.api.GetMyPubKey())
	require.NoError(t, err)
	err = a.api.NewContact(dto.ContactDTO{PubKey: hex.EncodeToString(pub), Alias: "Борис"})
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrV2NotBuilt)
	list, err := a.api.GetContacts()
	require.NoError(t, err)
	require.Empty(t, list)

	require.NoError(t, a.api.NewContact(dto.ContactDTO{PeerID: bNode, PubKey: st.Link, Alias: "Борис"}))
	list, err = a.api.GetContacts()
	require.NoError(t, err)
	require.Equal(t, []dto.ContactDTO{{PeerID: bNode, PubKey: bNode, Alias: "Борис"}}, list)

	require.NoError(t, a.api.SetContactProfile(bNode, "Боря", ""))
	list, err = a.api.GetContacts()
	require.NoError(t, err)
	require.Equal(t, "Боря", list[0].Alias)

	require.NoError(t, a.api.DeleteContact(bNode))
	list, err = a.api.GetContacts()
	require.NoError(t, err)
	require.Empty(t, list)
}
