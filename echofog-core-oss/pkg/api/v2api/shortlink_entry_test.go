package v2api

import (
	"context"
	"testing"
)

type expandingApp struct{ AppLayer }

func (expandingApp) ExpandLink(_ context.Context, text string) (string, error) {
	return "full of " + text, nil
}

type addedEntries struct {
	EntryScreen
	got []string
}

func (a *addedEntries) AddBootstrapNode(entry string) error {
	a.got = append(a.got, entry)
	return nil
}

// The entry list takes a short link: it is stored in its full form.
func TestAShortLinkIsExpandedForTheEntryList(t *testing.T) {
	list := &addedEntries{}
	if err := NewNetBackend(NetConfig{App: expandingApp{}, Entries: list}).AddBootstrapNode("a link"); err != nil {
		t.Fatal(err)
	}
	if len(list.got) != 1 || list.got[0] != "full of a link" {
		t.Fatalf("stored %q", list.got)
	}
}
