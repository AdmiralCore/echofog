package app_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

type journalOut struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (j *journalOut) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.b.Write(p)
}

func (j *journalOut) String() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.b.String()
}

func TestAVoiceRoomMadeAndFoundIsWrittenWithoutItsSecret(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "room", Name: "Комната", Voice: true}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	out := &journalOut{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(out, nil)))
	defer slog.SetDefault(old)
	c, err := alice.app.StartRoomCall(ctx, id, "room")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `msg="delivery: room created"`) {
		t.Fatalf("no line of the room made:\n%s", out.String())
	}
	w.drain()
	if _, err := bob.app.StartRoomCall(ctx, id, "room"); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{`msg="delivery: room announced"`, `msg="delivery: room found"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("no %s:\n%s", want, got)
		}
	}
	if strings.Contains(got, c.CallID) || strings.Contains(got, strings.TrimPrefix(c.CallID, "call_")) {
		t.Fatalf("the journal holds the secret of the call:\n%s", got)
	}
}
