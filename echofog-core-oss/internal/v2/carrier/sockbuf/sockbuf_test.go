package sockbuf

import (
	"net"
	"testing"
)

type fakeSock struct {
	rcvCap, sndCap int // what the "kernel" accepts at most
	rcv, snd       int
}

func (f *fakeSock) SetReadBuffer(n int) error  { f.rcv = min(n, f.rcvCap); return nil }
func (f *fakeSock) SetWriteBuffer(n int) error { f.snd = min(n, f.sndCap); return nil }
func (f *fakeSock) buffers() (int, int, bool)  { return f.rcv, f.snd, true }

func TestTuneAsksForEightMiBAndCountsAShortfall(t *testing.T) {
	Reset()
	f := &fakeSock{rcvCap: 208 << 10, sndCap: 208 << 10} // a stock Linux rmem_max
	r := tune(f, f.buffers)
	if r.ReadWanted != Wanted || r.WriteWanted != Wanted {
		t.Fatalf("asked %d/%d, want %d", r.ReadWanted, r.WriteWanted, Wanted)
	}
	if r.ReadGot != 208<<10 || r.WriteGot != 208<<10 {
		t.Fatalf("got %d/%d", r.ReadGot, r.WriteGot)
	}
	if !r.Short() {
		t.Fatal("208 KiB is below the 4 MiB floor and must count as short")
	}
	if s := Snapshot(); s.Sockets != 1 || s.Short != 1 {
		t.Fatalf("snapshot %+v", s)
	}
}

func TestTuneFullBufferIsNotShort(t *testing.T) {
	Reset()
	f := &fakeSock{rcvCap: 16 << 20, sndCap: 16 << 20}
	r := tune(f, f.buffers)
	if r.Short() || r.ReadGot != Wanted {
		t.Fatalf("%+v", r)
	}
	if s := Snapshot(); s.Short != 0 || s.Sockets != 1 {
		t.Fatalf("snapshot %+v", s)
	}
}

func TestTuneRealUDPSocket(t *testing.T) {
	Reset()
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r := Tune(c)
	if r.ReadWanted != Wanted {
		t.Fatalf("%+v", r)
	}
	if r.ReadGot < 0 {
		t.Fatalf("%+v", r)
	}
}

func TestTuneIgnoresAnObjectThatIsNotASocket(t *testing.T) {
	Reset()
	r := Tune(struct{}{})
	if r.ReadWanted != 0 || Snapshot().Sockets != 0 {
		t.Fatalf("%+v", r)
	}
}
