package nativecap

import "time"

// Source is a monitor or a window that can be shared.
type Source struct {
	ID        string `json:"id"`   // "monitor:<n>" or "window:<handle>"
	Kind      string `json:"kind"` // "monitor" | "window"
	Title     string `json:"title"`
	App       string `json:"app,omitempty"` // a window's program, e.g. "chrome.exe"
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	RefreshHz int    `json:"refreshHz,omitempty"` // a monitor's refresh rate
	Primary   bool   `json:"primary,omitempty"`
	Minimized bool   `json:"minimized,omitempty"` // a minimized window sends nothing until restored
}

// Options describe one native screen stream.
type Options struct {
	Source string // a Source ID
	// Width and Height bound the picture: the source is scaled down to fit, never up.
	Width, Height int
	FPS           int
	BitrateKbps   int
	Cursor        bool
	// Publish receives every RTP packet, paced; it must not keep the slice.
	Publish func(packet []byte)
	// MTU is the largest RTP packet to make.
	MTU int
	// OnEnd is called once, on a goroutine of its own, when the stream stops by itself (the window
	// closed, the GPU was reset).
	OnEnd func(err error)
	// Levels are the call's presets under the chosen one, which the stream goes down to when the
	// bitrate does not cover the chosen one, the viewers' screens show another frame rate better, or the
	// captured monitor cannot nearly fill the chosen frame rate
	// (see ladder); none keeps it at the chosen one.
	Levels []Level
	// OnLevel is told each change of level and why ("bitrate", "screens", "source"), on the stream's goroutine.
	OnLevel func(l Level, why string)
	// OnMinimized is told when the shared window is minimized (true) or shown again (false), on the
	// stream's goroutine, so it must not block. A minimized window shows no new picture; the stream
	// goes on and repeats the last one.
	OnMinimized func(minimized bool)
	// TemporalLayers is how many temporal layers to ask the encoder for (1: none); 0 picks by the
	// frame rate. An encoder that cannot make them sends one layer, as before.
	TemporalLayers int
	// RefRecovery asks for recovery without a keyframe from an encoder that can (the NVIDIA one
	// with temporal layers); without it the encoder is set up and announced as before.
	RefRecovery bool
}

// Stats are totals since the stream started, plus what it does now; the app turns totals into
// rates the same way it does for the webview's encoder.
type Stats struct {
	Captured      uint64    `json:"captured"`      // frames the capture delivered
	Encoded       uint64    `json:"encoded"`       // frames the encoder produced
	Sent          uint64    `json:"sent"`          // frames whose packets all went out
	Repeats       uint64    `json:"repeats"`       // frames sent again because the picture stood still for minFrameGap
	Skipped       uint64    `json:"skipped"`       // times a frame found the encoder busy and waited for it
	EncodeMode    string    `json:"encodeMode"`    // the encoder and its mode: "... · asynchronous", or "... · synchronous: the reason" (CAPTURE-FIX-3c)
	Superseded    uint64    `json:"superseded"`    // frames overwritten in the newest slot before they were encoded (CAPTURE-FIX-3)
	Steps         StepStats `json:"steps"`         // the last second's send steps and the loop's busy share (CAPTURE-FIX-3)
	GPU           *GPUState `json:"gpu,omitempty"` // the graphics card, read once a second; absent when it cannot be read (E30-ENC-LAT-1)
	Keyframes     uint64    `json:"keyframes"`     // IDR frames made
	KeyBytes      uint64    `json:"keyBytes"`      // bytes of those IDR frames (PIC-KF-0)
	KeyMaxBytes   uint64    `json:"keyMaxBytes"`   // the largest of them
	Bytes         uint64    `json:"bytes"`         // RTP bytes sent
	Packets       uint64    `json:"packets"`       // RTP packets sent
	EncodeSeconds float64   `json:"encodeSeconds"` // summed time from a frame going in to its bits coming out
	Width         int       `json:"width"`         // encoded size
	Height        int       `json:"height"`
	FPS           int       `json:"fps"`               // the frame rate it goes out at now
	Lowered       string    `json:"lowered,omitempty"` // why that is under the chosen quality: "bitrate", "screens", "source"
	SourceWidth   int       `json:"sourceWidth"`       // captured size
	SourceHeight  int       `json:"sourceHeight"`
	BitrateKbps   int       `json:"bitrateKbps"` // what the encoder is set to now
	Encoder       string    `json:"encoder"`     // e.g. "NVIDIA H.264 Encoder MFT"
	Adapter       string    `json:"adapter"`
	Hardware      bool      `json:"hardware"`
	// TemporalLayers is how many temporal layers the encoder makes, 1 when it makes none.
	TemporalLayers int     `json:"temporalLayers,omitempty"`
	PacerDelayMs   float64 `json:"pacerDelayMs"` // how long the last frame waited in the pacer
	// QPAvg and QPMax are the encoder's average quantiser per frame, averaged and maximum over the last full second
	// (0: the encoder does not say). They are gauges: After does not add them.
	QPAvg float64 `json:"qpAvg,omitempty"`
	QPMax int     `json:"qpMax,omitempty"`
}

// After adds the totals of an earlier capture of the same stream (a quality change restarts the
// encoder), so counters only grow and rates over the restart stay right.
func (s Stats) After(earlier Stats) Stats {
	s.Captured += earlier.Captured
	s.Repeats += earlier.Repeats
	s.Encoded += earlier.Encoded
	s.Sent += earlier.Sent
	s.Skipped += earlier.Skipped
	s.Superseded += earlier.Superseded
	s.Keyframes += earlier.Keyframes
	s.KeyBytes += earlier.KeyBytes
	s.KeyMaxBytes = max(s.KeyMaxBytes, earlier.KeyMaxBytes)
	s.Bytes += earlier.Bytes
	s.Packets += earlier.Packets
	s.EncodeSeconds += earlier.EncodeSeconds
	return s
}

// noteKeyframe counts one IDR frame of n bytes (PIC-KF-0).
func (s *Stats) noteKeyframe(n int) {
	s.Keyframes++
	s.KeyBytes += uint64(n)
	s.KeyMaxBytes = max(s.KeyMaxBytes, uint64(n))
}

// GPUState is what the NVIDIA card says about itself: its performance state (0 the highest, 8 idle), its clocks and
// how busy the video encoder is.
type GPUState struct {
	PState   int `json:"pstate"`
	ClockMHz int `json:"clockMHz"`
	MemMHz   int `json:"memMHz"`
	VideoMHz int `json:"videoMHz"` // the clock of the video engines, the encoder among them
	EncPct   int `json:"encPct"`
}

// minFrameGap is how long a still picture goes without a frame: a repeat of the last one keeps
// viewers from counting the wait as a freeze, at the cost of a few hundred bytes.
const minFrameGap = 100 * time.Millisecond

// AudioRate, two channels of 16 bits: the format StartAudio delivers (the app sizes its chunks by
// it on every system, though only Windows captures).
const (
	AudioRate          = 48000
	audioBytesPerFrame = 4
)

// frameClock decides when a picture goes to the encoder: on a steady beat at the target rate,
// with the newest picture. The capture runs at the screen's refresh rate, which is not a multiple
// of the beat, so a beat that finds nothing new does not lose its frame: the next picture goes out
// as soon as it comes. A still picture is repeated every minFrameGap.
type frameClock struct {
	interval time.Duration
	next     time.Time // the next beat
	last     time.Time // when the last frame went out
	fresh    bool      // a picture came since the last frame
	owed     bool      // a beat passed with nothing new
	repeat   bool      // the frame the last beat released is a repeat of the one before (nothing new)
}

// newFrameClock makes a clock for a stream of fps frames a second whose first beat is one interval
// from now.
func newFrameClock(fps int, now time.Time) *frameClock {
	iv := time.Second / time.Duration(max(fps, 1))
	return &frameClock{interval: iv, next: now.Add(iv), last: now}
}

// captured notes a new picture; true means it goes out now, for a beat that was owed.
func (c *frameClock) captured() bool {
	c.fresh = true
	return c.owed
}

// beat is called at c.next; true means a frame goes out now.
func (c *frameClock) beat(now time.Time) bool {
	c.next = c.next.Add(c.interval)
	if behind := now.Sub(c.next); behind > 0 {
		c.next = c.next.Add((behind/c.interval + 1) * c.interval) // late by beats: skip them
	}
	if c.fresh || now.Sub(c.last) >= minFrameGap {
		c.repeat = !c.fresh
		return true
	}
	c.owed = true
	return false
}

// sent notes that a frame went out.
func (c *frameClock) sent(now time.Time) {
	c.fresh, c.owed, c.last = false, false, now
}

// outputSize fits a w x h picture into maxW x maxH without enlarging it, in even numbers as NV12
// needs.
func outputSize(w, h, maxW, maxH int) (int, int) {
	if w <= 0 || h <= 0 {
		return maxW &^ 1, maxH &^ 1
	}
	if maxW > 0 && w > maxW {
		h, w = h*maxW/w, maxW
	}
	if maxH > 0 && h > maxH {
		w, h = w*maxH/h, maxH
	}
	return max(w&^1, 2), max(h&^1, 2)
}
