package reality2

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier/quicx"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/shape"
)

// maxRecordPlaintext is the most application data one TLS record carries (RFC 8446 §5.1).
const maxRecordPlaintext = 1 << 14

// tlsSide is what the carrier needs of the finished TLS session of either stack.
type tlsSide interface {
	net.Conn
}

// newTCPCarrier is the byte-stream carrier of reality2-tcp (wire.md §4.3, §5.2): the mux over the
// TLS application data. sealed is decided by the negotiated group (wire.md §8.5): a classical
// group makes the path sealed, and then padding stops being the record layer's job (below).
func newTCPCarrier(c tlsSide, client bool, cb [32]byte, sealed bool, prof *shape.Profile) *mux.Conn {
	m := mux.NewConn(wrapPadFor(c, sealed, prof, client),
		mux.ConnConfig{Client: client, ChannelBinding: cb, Sealed: sealed, Remote: c.RemoteAddr()})
	m.SetCarrierName("reality2-tcp") // ws2, which rides this, names it anew
	return m
}

// wrapPad is the writer the mux of a carrier writes to: the TLS connection itself, or a padding
// writer over it when the profile pads and the path is not sealed.
func wrapPad(c net.Conn, sealed bool, prof *shape.Profile) io.ReadWriteCloser {
	if !sealed && prof != nil && (prof.Pad != nil || len(prof.Buckets) > 0) {
		return &padConn{Conn: c, sender: shape.NewSender(prof, nil, false)}
	}
	return c
}

// wrapPadFor is wrapPad for the direction of one side of a carrier: the client's writes go up, the server's go down.
// A built-in TCP profile shapes the record sizes of the first RecordWindow bytes like a browser (wire.md §9).
func wrapPadFor(c net.Conn, sealed bool, prof *shape.Profile, client bool) io.ReadWriteCloser {
	if !sealed && prof != nil && prof.Records != nil {
		wire := recordLen
		// ws2: the TLS runs inside WebSocket messages, and the border sees the outer record of each message
		if o, ok := outerFraming(c); ok {
			wire = func(plain int) int { return o.OuterRecordLen(plain + tlsInnerOverhead) }
		}
		if sh := shape.NewRecordShaper(prof, client, wire, nil); sh != nil {
			return &padConn{Conn: c, sender: shape.NewSender(prof, nil, false), shaper: sh}
		}
	}
	return wrapPad(c, sealed, prof)
}

// tlsInnerOverhead is what a TLS 1.3 record adds to its plaintext: the 5-byte header, the content type and the tag.
const tlsInnerOverhead = 5 + 1 + 16

// recordLen is the length a border sees for a TLS 1.3 record of plain bytes of plaintext (header not counted).
func recordLen(plain int) int { return plain + 1 + 16 }

// framer is a message connection under the TLS of a carrier (ws2) that can tell the length of the record its
// messages end up in.
type framer interface{ OuterRecordLen(payload int) int }

// outerFraming finds the framer under a TLS side, if there is one.
func outerFraming(c net.Conn) (framer, bool) {
	for depth := 0; c != nil && depth < 6; depth++ {
		if f, ok := c.(framer); ok {
			return f, true
		}
		u, ok := c.(interface{ NetConn() net.Conn })
		if !ok {
			return nil, false
		}
		c = u.NetConn()
	}
	return nil, false
}

// padConn adds PADDING frames (wire.md §6.4) to what the mux writes, so that TLS records follow
// the shape profile (wire.md §4.3, §9): during the profile's padding budget each write, which the
// mux makes of whole frames and which fits one record, is rounded up by PadFor. It is the only
// padding mechanism on TCP carriers (V6).
//
// Padding is not applied on a sealed path: there the mux turns the stream into sealed records
// (wire.md §8.5) at a point the byte layer cannot see, and a plaintext PADDING frame after that
// point would end the path. The records of a sealed path carry their own padding (§8.4).
//
// padConn is used by the mux's single writer goroutine, so the sender needs no lock.
type padConn struct {
	net.Conn
	sender *shape.Sender
	shaper *shape.RecordShaper // browser record sizes (default-tls), when set it takes the place of the sender
}

// Write pads p when it fits one record and the budget allows; larger writes pass through (the TLS
// layer splits them) and only spend the budget.
func (p *padConn) Write(b []byte) (int, error) {
	if p.shaper != nil {
		if pieces := p.shaper.Plan(len(b)); pieces != nil {
			return p.writePieces(b, pieces)
		}
		return p.Conn.Write(b)
	}
	pad := p.sender.PadFor(len(b))
	if pad > maxRecordPlaintext-len(b) {
		pad = maxRecordPlaintext - len(b)
	}
	if pad <= 0 || len(b) > maxRecordPlaintext {
		return p.Conn.Write(b)
	}
	frm, ok := paddingFrame(pad)
	if !ok {
		return p.Conn.Write(b)
	}
	out := make([]byte, 0, len(b)+len(frm))
	out = append(out, b...)
	out = append(out, frm...)
	if _, err := p.Conn.Write(out); err != nil {
		return 0, err
	}
	return len(b), nil
}

// writePieces sends b as the records the shaper planned: each piece is one write, so one TLS record, and the padding
// frame follows the data of the last piece, which ends on a frame boundary (b is whole frames).
func (p *padConn) writePieces(b []byte, pieces []shape.Piece) (int, error) {
	off := 0
	for _, pc := range pieces {
		out := b[off : off+pc.Data]
		if pc.Pad > 0 {
			if frm, ok := paddingFrame(pc.Pad); ok {
				out = append(append(make([]byte, 0, pc.Data+pc.Pad), out...), frm...)
			}
		}
		if _, err := p.Conn.Write(out); err != nil {
			return off, err
		}
		off += pc.Data
	}
	return len(b), nil
}

// paddingFrame returns a PADDING frame of exactly n bytes, or false when n is too small for the
// frame header (type, flags, length: 3 bytes).
func paddingFrame(n int) ([]byte, bool) {
	const minFrame = 3
	if n < minFrame {
		return nil, false
	}
	payload := n - minFrame
	if payload >= 64 { // the length no longer fits one varint byte
		payload = n - (minFrame + 1)
	}
	b := frame.AppendFrameHeader(make([]byte, 0, n), frame.TypePadding, 0, uint64(payload))
	b = append(b, make([]byte, payload)...)
	if len(b) != n {
		return nil, false
	}
	return b, true
}

// tlsFacts reads the channel binding of a finished TLS session.
func channelBinding(export func(label string, ctx []byte, n int) ([]byte, error)) ([32]byte, error) {
	var cb [32]byte
	b, err := export(quicx.ChannelBindingLabel, nil, len(cb))
	if err != nil {
		return cb, fmt.Errorf("reality2: channel binding: %w", err)
	}
	copy(cb[:], b)
	return cb, nil
}

// isPostQuantumGroup mirrors quicx: only X25519MLKEM768 gives post-quantum confidentiality; every
// other group, an unknown zero included, runs the path in sealed mode (wire.md §5.1).
func isPostQuantumGroup(g uint16) bool { return tls.CurveID(g) == tls.X25519MLKEM768 }

// settle bounds a blocking call on a connection by a deadline and clears it afterwards.
func settle(c net.Conn, d time.Duration) func() {
	_ = c.SetDeadline(time.Now().Add(d))
	return func() { _ = c.SetDeadline(time.Time{}) }
}
