package v2api

import (
	"context"
	"errors"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// fakeMessenger stands in for the app layer: it embeds the interface and answers the two calls the test makes.
type fakeMessenger struct {
	Messenger
	page app.ChatPage
}

func (f fakeMessenger) ChatHistory(ctx context.Context, ref app.ChatRef, cursor string, limit int) (app.ChatPage, error) {
	return f.page, nil
}

func (f fakeMessenger) NodeOfPeer(s string) (string, bool) { return "node-" + s, true }

func (f fakeMessenger) DMWritable(string) bool { return false }

// The message backend (chats, groups, files) is in the shared package: a host builds it over an app layer
// without the desktop facade (E19-2c-2), and what the app layer cannot do yet answers ErrNotBuilt.
func TestTheMessageBackendStandsWithoutTheFacade(t *testing.T) {
	m := fakeMessenger{page: app.ChatPage{Messages: []convlog.Message{{ID: "m1", Author: "peer"}}, Next: "n"}}
	b := NewMsgBackend(m)
	p, err := b.ChatHistory(ChatRef{Kind: "dm", ID: "x"}, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Messages) != 1 || p.Messages[0].ID != "m1" || p.Messages[0].Author != "node-peer" || p.Next != "n" {
		t.Fatalf("history through the backend: %+v", p)
	}
	if b.App() == nil {
		t.Fatal("the backend gives back the app layer it stands on")
	}
	if err := b.ResetEncryptionSession("peer"); !errors.Is(err, ErrNotBuilt) {
		t.Fatalf("a chat call the app layer cannot do: %v", err)
	}
}
