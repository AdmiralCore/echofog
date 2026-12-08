package reality2

import (
	"bytes"
	"net"
	"sync/atomic"
	"time"
)

// HelloSplitPause is the pause between the two segments of a split ClientHello. It is far below the
// server's wait for a first record (FirstRecordTimeout) and below one round trip of a slow path.
const HelloSplitPause = 15 * time.Millisecond

// splitHelloConn sends the first write of a connection, the ClientHello record, as two TCP
// segments cut inside the SNI host name, with a short pause between them (SURV-7, variant A). A
// middlebox that reads the SNI from the first segment alone then sees half a name. The bytes on
// the stream are unchanged, so the server reads the same record and needs no change; a middlebox
// that reassembles the stream is not helped (that is variant B, SURV-7 report). Only the first
// write is touched; later writes pass through.
type splitHelloConn struct {
	net.Conn
	sni   []byte
	pause time.Duration
	used  atomic.Bool
}

func newSplitHelloConn(c net.Conn, sni string) net.Conn {
	return &splitHelloConn{Conn: c, sni: []byte(sni), pause: HelloSplitPause}
}

func (c *splitHelloConn) Write(p []byte) (int, error) {
	if c.used.Swap(true) {
		return c.Conn.Write(p)
	}
	// A TLS handshake record whose body holds the host name; anything else goes out as it is.
	i := bytes.Index(p, c.sni)
	if len(p) < 5 || p[0] != 0x16 || i < 0 || len(c.sni) < 2 {
		return c.Conn.Write(p)
	}
	cut := i + len(c.sni)/2 // inside the name: both segments hold part of it
	n, err := c.Conn.Write(p[:cut])
	if err != nil {
		return n, err
	}
	t := time.NewTimer(c.pause)
	defer t.Stop()
	<-t.C
	m, err := c.Conn.Write(p[cut:])
	return n + m, err
}
