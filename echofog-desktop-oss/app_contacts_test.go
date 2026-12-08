package main

import (
	"errors"
	"testing"

	api "github.com/echofog/echofog-core/pkg/api/node"
	"github.com/echofog/echofog-core/pkg/dto"
)

type fakeLinkContacts struct {
	node     string
	parseErr error
	addErr   error
	added    []dto.ContactDTO
}

func (f *fakeLinkContacts) ParseInvite(string) (api.InviteInfo, error) {
	if f.parseErr != nil {
		return api.InviteInfo{}, f.parseErr
	}
	return api.InviteInfo{PeerID: f.node, Protocol: 2}, nil
}

func (f *fakeLinkContacts) NewContact(c dto.ContactDTO) error {
	f.added = append(f.added, c)
	return f.addErr
}

// On protocol 2 the box holds a link: it reaches the core as it was typed (the card is base64, so its
// case matters), and the answer names the contact by the node ID of the link.
func TestAddContactByLinkKeepsTheLinkAndAnswersWithTheNode(t *testing.T) {
	const link = "echofog://join?v=2&card=AbCdEf"
	f := &fakeLinkContacts{node: "aa11"}
	got, err := addContactByLink(f, "  "+link+" ", " Аня ")
	if err != nil {
		t.Fatal(err)
	}
	want := dto.ContactDTO{PeerID: "aa11", PubKey: "aa11", Alias: "Аня"}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if len(f.added) != 1 || f.added[0] != (dto.ContactDTO{PeerID: "aa11", PubKey: link, Alias: "Аня"}) {
		t.Fatalf("the core got %+v", f.added)
	}
}

func TestAddContactByLinkReturnsTheRefusalOfTheCore(t *testing.T) {
	refusal := errors.New("отказ ядра")
	f := &fakeLinkContacts{parseErr: errors.New("не ссылка"), addErr: refusal}
	got, err := addContactByLink(f, "ABCD", "Аня")
	if !errors.Is(err, refusal) {
		t.Fatalf("the answer of NewContact is the one the window shows, got %v", err)
	}
	if got != (dto.ContactDTO{}) {
		t.Fatalf("no contact on a refusal, got %+v", got)
	}
}

func TestAddContactByLinkNeedsAName(t *testing.T) {
	f := &fakeLinkContacts{node: "aa11"}
	if _, err := addContactByLink(f, "echofog://join?v=2&card=A", "  "); err == nil {
		t.Fatal("a contact needs a name")
	}
	if len(f.added) != 0 {
		t.Fatalf("nothing reaches the core without a name: %+v", f.added)
	}
}
