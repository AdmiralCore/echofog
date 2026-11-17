package lan

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/netip"
	"reflect"
	"regexp"
	"testing"
	"time"
)

// R18: nothing the feature writes to the log carries an address, a tag, a nonce, a contact or a key, and the
// counters are plain numbers. The feature logs nothing itself; this test fixes that, and checks the
// default logger during a full exchange and a flood.
func TestNoIdentifiersInLogsOrMetrics(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	a, b, l, clk := pair(t)
	l.run(a, a.e.Beacons(a.ifc))
	junk := make([]byte, PacketLen)
	for i := 0; i < 5000; i++ {
		rand.Read(junk)
		b.e.Receive(b.ifc, netip.AddrPortFrom(netip.AddrFrom4([4]byte{192, 168, 1, byte(30 + i%100)}), 4000), false, junk)
		if i%500 == 0 {
			clk.Add(time.Second)
		}
	}
	out := buf.String()
	ip := regexp.MustCompile(`\d+\.\d+\.\d+\.\d+|fe80|[0-9a-f]{16,}`)
	if ip.MatchString(out) || bytes.Contains(buf.Bytes(), []byte(hex.EncodeToString(a.id[:4]))) {
		t.Fatalf("identifier in the log: %q", out)
	}
	rt := reflect.TypeOf(Stats{})
	for i := 0; i < rt.NumField(); i++ {
		if rt.Field(i).Type.Kind() != reflect.Uint64 {
			t.Fatalf("metric %s is not a counter", rt.Field(i).Name)
		}
	}
}
