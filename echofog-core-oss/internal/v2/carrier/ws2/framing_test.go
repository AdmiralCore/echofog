package ws2

import "testing"

// SURV-6b: what the border sees of a WebSocket message is its outer TLS record.
func TestOuterRecordLenCountsTheWebSocketAndTLSFraming(t *testing.T) {
	srv, cli := &conn{}, &conn{client: true}
	for _, c := range []struct {
		payload, server, client int
	}{
		{0, 2 + 17, 2 + 4 + 17},
		{100, 100 + 2 + 17, 100 + 2 + 4 + 17},
		{125, 125 + 2 + 17, 125 + 2 + 4 + 17},
		{126, 126 + 4 + 17, 126 + 4 + 4 + 17},
		{16384, 16384 + 4 + 17, 16384 + 4 + 4 + 17},
	} {
		if got := srv.OuterRecordLen(c.payload); got != c.server {
			t.Errorf("server, payload %d: %d, want %d", c.payload, got, c.server)
		}
		if got := cli.OuterRecordLen(c.payload); got != c.client {
			t.Errorf("client, payload %d: %d, want %d", c.payload, got, c.client)
		}
	}
}
