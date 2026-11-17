package reality2

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier/reality2/chromefp"
)

// TestDialerHelloIsTheNewestSnapshot (SURV-6a'): the bytes the reality2-tcp dialer really puts on
// the wire, token and all, are the newest stored Chrome hello field by field, JA4 included; no
// allow-list is read. (The same hello is gated for the extension permutation and the GREASE draw in
// chromehello's own test.)
func TestDialerHelloIsTheNewestSnapshot(t *testing.T) {
	files, err := filepath.Glob("chromefp/testdata/chrome-*-tcp.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no Chrome TCP snapshot: %v", err)
	}
	newest := files[len(files)-1] // the names sort by version while the majors have the same width
	var want chromefp.Sample
	b, err := os.ReadFile(newest)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	r := newTCPRig(t)
	for i := 0; i < 5; i++ {
		cli, srv := net.Pipe()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		go func() { _, _ = NewTCPDialer(TCPDialerConfig{}).DialOver(ctx, cli, r.card, r.addr, "127.0.0.1:443") }()
		_ = srv.SetReadDeadline(time.Now().Add(5 * time.Second))
		hdr := make([]byte, 5)
		if _, err := io.ReadFull(srv, hdr); err != nil {
			t.Fatal(err)
		}
		body := make([]byte, binary.BigEndian.Uint16(hdr[3:]))
		if _, err := io.ReadFull(srv, body); err != nil {
			t.Fatal(err)
		}
		cancel()
		srv.Close()
		got, err := chromefp.Parse(body)
		if err != nil {
			t.Fatal(err)
		}
		got.Source = "ours"
		for _, d := range chromefp.Compare(&want, got) {
			t.Errorf("the dialer's hello differs from %s: %s", filepath.Base(newest), d)
		}
	}
}
