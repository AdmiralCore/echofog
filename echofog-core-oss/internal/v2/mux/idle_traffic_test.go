package mux

import (
	"os"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/shape"
)

// TestIdleTrafficMeasurement is the SURV-3 measurement of the idle overhead: one direction of a
// session that carries no data, padded with the built-in default-udp profile (idle_pad_ms
// [500, 4000], pad [0, 48]) and PING/PONG keepalive. It is skipped in CI because it runs in real
// time; run it with ECHOFOG_IDLE_TRAFFIC=1 and read the numbers from -v.
//
//	ECHOFOG_IDLE_TRAFFIC=1 ECHOFOG_IDLE_TRAFFIC_DURATION=120s go test ./internal/v2/mux -run TestIdleTrafficMeasurement -v
//
// ECHOFOG_IDLE_TRAFFIC_PAUSE=0 keeps the padding train on the air for the whole run; without it the
// session uses the default quiet windows (IdlePadQuietAfter = 60 s, IdlePadPause = 90 s).
func TestIdleTrafficMeasurement(t *testing.T) {
	if os.Getenv("ECHOFOG_IDLE_TRAFFIC") == "" {
		t.Skip("set ECHOFOG_IDLE_TRAFFIC=1 to measure idle traffic in real time")
	}
	dur := 60 * time.Second
	if v := os.Getenv("ECHOFOG_IDLE_TRAFFIC_DURATION"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			t.Fatalf("ECHOFOG_IDLE_TRAFFIC_DURATION: %v", err)
		}
		dur = d
	}
	paused := os.Getenv("ECHOFOG_IDLE_TRAFFIC_PAUSE") != "0"

	pr := sessionPair(t, false, func(a, b *Config) {
		for _, c := range []*Config{a, b} {
			c.Features = append(c.Features, frame.FeatureIdlePadding)
			p, err := shape.Builtin(shape.IDDefaultUDP)
			if err != nil {
				t.Fatal(err)
			}
			snd := shape.NewSender(p, nil, false)
			c.IdlePad = func() (time.Duration, int, bool) {
				gap, ok := snd.IdlePad()
				if !ok {
					return 0, 0, false
				}
				return gap, snd.PadFor(0), true
			}
			if !paused {
				c.IdlePadQuietAfter = -1
			}
		}
	})
	base := pr.path0.ta.Bytes()
	time.Sleep(dur)
	wire := pr.path0.ta.Bytes()[len(base):]

	var pads, pings, pongs, frames int
	var walk func(b []byte)
	walk = func(b []byte) {
		for len(b) > 0 {
			f, n, err := frame.ParseFrame(b, nil)
			if err != nil {
				return
			}
			b = b[n:]
			switch f.Type {
			case frame.TypeMuxStream:
				m, err := frame.ParseMuxStream(f.Payload)
				if err == nil {
					walk(m.Data)
				}
			case frame.TypePadding:
				pads++
			case frame.TypePing:
				pings++
			case frame.TypePong:
				pongs++
			}
			frames++
		}
	}
	walk(wire)
	perMin := float64(len(wire)) * float64(time.Minute) / float64(dur)
	t.Logf("idle traffic (one direction, default-udp, pause=%v, %v): %d bytes = %.0f B/min; frames %d, PADDING %d, PING %d, PONG %d",
		paused, dur, len(wire), perMin, frames, pads, pings, pongs)
	if len(wire) == 0 {
		t.Fatal("no idle traffic at all: the feature was not negotiated")
	}
}
