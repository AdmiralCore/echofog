package chatcrypto

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"google.golang.org/protobuf/proto"
)

func marshalPQ(t *testing.T, m *chatpb.SecureMessage) []byte {
	t.Helper()
	out, err := objects.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPQFieldIsEmptyWhenSent(t *testing.T) {
	a, b, init, _ := pair(t)
	if _, err := accept(t, b, a, init); err != nil {
		t.Fatal(err)
	}
	raw, err := b.c.Encrypt(a.device(), []byte("plain"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := chatpb.ParseSecureMessage(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.GetHeader().GetPq()) != 0 || m.GetHeader().GetPqVersion() != 0 {
		t.Fatal("the reserved field is set")
	}
	if got, err := a.c.Decrypt(b.device(), raw); err != nil || string(got) != "plain" {
		t.Fatalf("Decrypt: %q, %v", got, err)
	}
}

func TestPQFieldOfAnUnknownVersionIsIgnored(t *testing.T) {
	a, b, init, _ := pair(t)
	if _, err := accept(t, b, a, init); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(old)

	m, err := b.c.EncryptPQ(a.device(), []byte("later"), 9, repeat(0x5a, 1184))
	if err != nil {
		t.Fatal(err)
	}
	// the field is part of what the message authenticates: changed or removed, nothing opens
	for name, change := range map[string]func(h *chatpb.RatchetHeader){
		"bytes":   func(h *chatpb.RatchetHeader) { h.Pq = repeat(0x5b, 1184) },
		"version": func(h *chatpb.RatchetHeader) { h.PqVersion = 10 },
		"removed": func(h *chatpb.RatchetHeader) { h.Pq, h.PqVersion = nil, 0 },
	} {
		bad := proto.Clone(m).(*chatpb.SecureMessage)
		change(bad.Header)
		if _, err := a.c.Decrypt(b.device(), marshalPQ(t, bad)); !errors.Is(err, ErrRejected) {
			t.Errorf("%s changed: %v, want ErrRejected", name, err)
		}
	}
	got, err := a.c.Decrypt(b.device(), marshalPQ(t, m))
	if err != nil || string(got) != "later" {
		t.Fatalf("a letter with an unknown step: %q, %v", got, err)
	}
	if !strings.Contains(log.String(), "post-quantum field ignored") {
		t.Errorf("nothing in the journal: %q", log.String())
	}
}

func TestPQFieldIsBounded(t *testing.T) {
	m := &chatpb.SecureMessage{Header: &chatpb.RatchetHeader{RatchetKey: repeat(1, 32), Pq: repeat(2, 4097), PqVersion: 1},
		Ciphertext: repeat(3, 64)}
	if _, err := chatpb.ParseSecureMessage(marshalPQ(t, m)); err == nil {
		t.Fatal("a field of 4097 bytes was parsed")
	}
	m.Header.Pq = repeat(2, 4096)
	if _, err := chatpb.ParseSecureMessage(marshalPQ(t, m)); err != nil {
		t.Fatalf("4096 bytes: %v", err)
	}
}
