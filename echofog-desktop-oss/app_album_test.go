package main

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// the window gets the bytes of a file only when they are a picture by their content, whatever the name says
func TestOnlyAPictureIsHandedToTheWindow(t *testing.T) {
	dir := t.TempDir()
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	got, err := pictureDataURL(write("a.png", png))
	if err != nil || !strings.HasPrefix(got, "data:image/png;base64,") {
		t.Fatalf("a picture: %.40q %v", got, err)
	}
	for name, b := range map[string][]byte{
		"page.jpg":   []byte("<!DOCTYPE html><script>1</script>"),
		"draw.svg":   []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"/>"),
		"secret.png": []byte("not a picture at all"),
		"huge.png":   append(append([]byte(nil), png...), make([]byte, maxViewPicture)...),
	} {
		if got, err := pictureDataURL(write(name, b)); err == nil || got != "" {
			t.Fatalf("%s was handed over: %.40q", name, got)
		}
	}
}

// an album goes only by tickets of this chat: one that is not refuses the whole album
func TestAnAlbumNeedsATicketOfThisChatForEveryFile(t *testing.T) {
	a := &App{files: newFileTickets()}
	mine := a.files.issue(dropTarget("dm", "bob"), "/x/a.jpg")
	theirs := a.files.issue(dropTarget("dm", "carol"), "/x/b.jpg")
	if err := a.SendPickedAlbum("dm", "bob", "", "", []string{mine, theirs}, ""); !errors.Is(err, errFileTicket) {
		t.Fatalf("a ticket of another chat: %v", err)
	}
	if err := a.SendPickedAlbum("dm", "bob", "", "", []string{"nothing", mine}, ""); !errors.Is(err, errFileTicket) {
		t.Fatalf("an unknown ticket: %v", err)
	}
}
