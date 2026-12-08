package service

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// TestExitUDPOpenVectorUnderProductLimiter parses the exit/2 UDP_OPEN vector with an access
// generation under the limiter exit/server.go puts on the stream (Version.Limiter of the builtin
// table). services.md §7 allows 40 bytes for UDP_OPEN; the 16-byte generation makes the body 20.
func TestExitUDPOpenVectorUnderProductLimiter(t *testing.T) {
	t.Parallel()

	var v struct {
		Frames []struct {
			Name    string `json:"name"`
			Type    uint64 `json:"type"`
			Encoded string `json:"encoded"`
		} `json:"frames"`
	}
	b, err := os.ReadFile(filepath.Join("..", "testdata", "frames.json"))
	if err != nil {
		t.Fatalf("read frames.json: %v", err)
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("parse frames.json: %v", err)
	}
	var encoded string
	for _, c := range v.Frames {
		if c.Name != "exit/2 UDP_OPEN with an access generation" {
			continue
		}
		if c.Type != 0x43 {
			t.Fatalf("vector type = %#x, want 0x43", c.Type)
		}
		encoded = c.Encoded
	}
	if encoded == "" {
		t.Fatal("vector exit/2 UDP_OPEN with an access generation not found")
	}
	raw, err := hex.DecodeString(encoded)
	if err != nil {
		t.Fatalf("vector hex: %v", err)
	}

	sp, ok := Builtin(Exit)
	if !ok {
		t.Fatal("exit/2 is not in the builtin table")
	}
	lim := sp.Versions[2].Limiter()
	f, n, err := frame.ParseFrame(raw, lim)
	if err != nil {
		t.Fatalf("ParseFrame(UDP_OPEN with a generation) = %v", err)
	}
	if n != len(raw) || f.Type != 0x43 || len(f.Payload) != 20 {
		t.Fatalf("ParseFrame = %+v, %d bytes; want type 0x43 and a 20-byte payload", f, n)
	}
	if max, known := lim(0x43); !known || max != 40 {
		t.Fatalf("exit/2 UDP_OPEN limit = %d known=%v, want 40 (services.md §7)", max, known)
	}

	// The maximum is 40 and stays a real bound: 40 bytes pass the frame layer, 41 do not.
	at := frame.AppendFrame(nil, frame.Frame{Type: 0x43, Payload: make([]byte, 40)})
	if _, _, err := frame.ParseFrame(at, lim); err != nil {
		t.Fatalf("40-byte UDP_OPEN frame: %v", err)
	}
	over := frame.AppendFrame(nil, frame.Frame{Type: 0x43, Payload: make([]byte, 41)})
	var tooLarge *frame.TooLargeError
	if _, _, err := frame.ParseFrame(over, lim); !errors.As(err, &tooLarge) || tooLarge.Max != 40 {
		t.Fatalf("41-byte UDP_OPEN frame: %v, want TooLarge at 40", err)
	}
}
