package node

import (
	"errors"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

func TestStorageUsageDTONamesChatsTheWayTheUIDoes(t *testing.T) {
	got := storageUsageDTO(app.StorageUsage{Media: 5, Total: 9, MediaLimit: 2 << 30,
		Chats: []app.StorageChat{{Ref: app.ChatRef{Kind: app.KindDM, ID: "aa"}, Bytes: 3, Files: 1}, {Ref: app.ChatRef{Kind: app.KindGroup, ID: "g1"}, Bytes: 2, Files: 2}}})
	if got.Media != 5 || got.Total != 9 || got.MediaLimit != 2<<30 || len(got.Chats) != 2 || got.Chats[0].ChatID != "d:aa" || got.Chats[1].ChatID != "g:g1" {
		t.Fatalf("%+v", got)
	}
	if storageUsageDTO(app.StorageUsage{}).Chats == nil {
		t.Fatal("no chats must be an empty list, not null, for the UI")
	}
}

func TestStorageWithoutTheV2App(t *testing.T) {
	n := &NodeApi{}
	if _, err := n.StorageUsage(); !errors.Is(err, ErrNoStorage) {
		t.Fatalf("StorageUsage: %v", err)
	}
	if err := n.SetMediaLimit(1); !errors.Is(err, ErrNoStorage) {
		t.Fatalf("SetMediaLimit: %v", err)
	}
	if _, err := n.ClearMediaCache(); !errors.Is(err, ErrNoStorage) {
		t.Fatalf("ClearMediaCache: %v", err)
	}
}
