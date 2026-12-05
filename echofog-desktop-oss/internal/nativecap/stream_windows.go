//go:build windows

package nativecap

import (
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// nv12Slots is how many converted frames may be with the encoder at once; a frame that finds none
// free is skipped (the encoder is behind) rather than overwriting one being encoded.
const nv12Slots = 4

var (
	availOnce sync.Once
	availErr  error
)

// Available reports why this computer cannot stream its screen natively, or nil when it can:
// Windows.Graphics.Capture and a hardware H.264 encoder are both there. Checked once.
func Available() error {
	availOnce.Do(func() {
		ready := make(chan error, 1)
		go func() {
			undo, err := mtaThread()
			if err != nil {
				ready <- err
				return
			}
			defer undo()
			if !captureSupported() {
				ready <- errors.New("Windows.Graphics.Capture is not available (Windows 10 1903 or newer is needed)")
				return
			}
			if err := mfStartup(); err != nil {
				ready <- err
				return
			}
			_, free, err := hardwareEncoders()
			if err != nil {
				ready <- err
				return
			}
			free()
			ready <- nil
		}()
		availErr = <-ready
	})
	return availErr
}

// Stream is one running native screen stream.
type Stream struct {
	timing stepTiming // the send steps of the last second, counted by the loop only (CAPTURE-FIX-3)
	o      Options
	stop   chan struct{}
	done   chan struct{}
	ended  atomic.Bool // stopped by Stop, not by itself

	wantKey atomic.Bool
	wantRec atomic.Bool // a recovery frame is wanted: the next picture goes at once
	// layersWanted is the count of temporal layers asked from outside, 0: all (layers_set_windows.go)
	layersWanted atomic.Int32
	bitrate      atomic.Uint64
	viewers      atomic.Pointer[[]int] // the refresh rates of the viewers' screens

	enc     atomic.Pointer[encRef] // a change of level replaces it
	encMu   sync.Mutex             // keeps a bitrate change off an encoder being closed
	pacer   *pacer
	pk      *packetizer
	tsAt    uint32        // RTP timestamp of pts 0
	base    time.Duration // qpcNow at the start: pts 0
	lastPts time.Duration

	mu    sync.Mutex
	slots [nv12Slots]nv12Slot
	st    Stats
	qp    qpTiming
}

// nv12Slot is one NV12 frame: the converter writes it, the encoder reads it. It is busy from the moment
// it goes to the encoder until the frame it made comes out of it (matched by pts, see onFrame), and is
// not written meanwhile.
type nv12Slot struct {
	tex, view unsafe.Pointer
	busy      bool
	pts       time.Duration
}

// Start opens the source and the encoder and begins sending; it returns once the first part
// worked or failed, so the caller can fall back to the webview at once.
func Start(o Options) (*Stream, error) {
	if o.FPS <= 0 || o.BitrateKbps <= 0 || o.Publish == nil {
		return nil, errors.New("native stream: fps, bitrate and a publisher are needed")
	}
	if o.MTU <= 0 {
		o.MTU = 1100
	}
	s := &Stream{o: o, stop: make(chan struct{}), done: make(chan struct{}), tsAt: rand.Uint32()}
	s.bitrate.Store(uint64(o.BitrateKbps) * 1000)
	ready := make(chan error, 1)
	go s.run(ready)
	if err := <-ready; err != nil {
		<-s.done
		return nil, err
	}
	return s, nil
}

// SetBitrate is the rate control's cap for the encoder, in bits per second.
func (s *Stream) SetBitrate(bps uint64) {
	if bps == 0 {
		return
	}
	s.bitrate.Store(bps)
	s.encMu.Lock()
	if e := s.cur(); e != nil {
		e.setBitrate(uint32(min(bps, 1<<31)))
	}
	s.encMu.Unlock()
	if s.pacer != nil {
		s.pacer.bitrate.Store(bps)
	}
}

// RequestKeyframe makes the next frame an IDR (a viewer joined or lost packets).
func (s *Stream) RequestKeyframe() { s.wantKey.Store(true) }

// SetViewerRates gives the refresh rates of the viewers' screens (0: not known), which the frame
// rate follows (pickFPS).
func (s *Stream) SetViewerRates(hz []int) {
	hz = append([]int(nil), hz...)
	s.viewers.Store(&hz)
}

// viewerRates is what SetViewerRates last gave (nil: no viewer reported a screen).
func (s *Stream) viewerRates() []int {
	if p := s.viewers.Load(); p != nil {
		return *p
	}
	return nil
}

// closeEncoder closes an encoder with encMu held, so SetBitrate (called from the call's rate loop on
// another goroutine) never touches one that is being closed.
func (s *Stream) closeEncoder(e frameEncoder) {
	s.encMu.Lock()
	e.close()
	s.encMu.Unlock()
}

// Stats returns the totals so far.
func (s *Stream) Stats() Stats {
	s.mu.Lock()
	st := s.st
	s.mu.Unlock()
	if p := s.pacer; p != nil {
		st.Sent, st.Packets, st.Bytes = p.frames.Load(), p.packets.Load(), p.sentBytes.Load()
		st.PacerDelayMs = float64(p.lastDelay.Load()) / 1e6
	}
	if e := s.cur(); e != nil {
		st.BitrateKbps = int(e.rateBps() / 1000)
	}
	return st
}

// Stop ends the stream and waits until everything is released.
func (s *Stream) Stop() {
	if s.ended.CompareAndSwap(false, true) {
		close(s.stop)
	}
	<-s.done
}

// Done is closed once the stream ended, by Stop or by itself.
func (s *Stream) Done() <-chan struct{} { return s.done }

// run is the stream's goroutine, for its whole life. It opens everything in the order the pipeline
// needs it (device, capture, converter, NV12 frames, packetizer, pacer, encoder), reports the outcome of
// that to Start through ready, then loops on one select: a picture arrived, the frame beat, the encoder
// asked for a frame, or the once-a-second check (source gone, GPU reset, encoder failed, quality ladder).
// Everything it opened is released by defers in the reverse order, whatever ends the loop. A COM object
// is only ever touched from this goroutine, the encoder's event goroutine and (for the bitrate)
// SetBitrate, which is why it stays on one locked OS thread in the multithreaded apartment.
func (s *Stream) run(ready chan<- error) {
	defer close(s.done)
	started := false
	var endErr error
	defer func() {
		if !started {
			ready <- endErr
			return
		}
		if !s.ended.Swap(true) && s.o.OnEnd != nil {
			go s.o.OnEnd(endErr) // it may stop or start streams, which wait for this one to end
		}
	}()
	undo, err := mtaThread()
	if err != nil {
		endErr = err
		return
	}
	defer undo()
	defer streamThread("Capture")()

	d, err := newDevice()
	if err != nil {
		endErr = fmt.Errorf("Direct3D 11: %w", err)
		return
	}
	defer d.close()
	d.refWanted = s.o.RefRecovery
	defer raiseStreamGPU(d)()
	tg, err := target(s.o.Source)
	if err != nil {
		endErr = err
		return
	}
	c, err := newWGCCapture(d, tg, s.o.Cursor, time.Millisecond, streamPoolBuffers)
	if err != nil {
		endErr = fmt.Errorf("capture: %w", err)
		return
	}
	defer c.close()
	top := Level{Width: s.o.Width, Height: s.o.Height, FPS: s.o.FPS, Kbps: s.o.BitrateKbps}
	lad := s.startLadder(top)
	sourceHz := refreshRate(tg)
	lad.follow(top.FPS, sourceHz, s.viewerRates())
	lv := lad.start(int(s.bitrate.Load()/1000), time.Now())
	outW, outH := outputSize(int(c.contentW), int(c.contentH), lv.Width, lv.Height)
	fps := lv.FPS
	conv, err := newConverter(d, uint32(c.poolW), uint32(c.poolH), uint32(outW), uint32(outH), false)
	if err != nil {
		endErr = fmt.Errorf("video processor: %w", err)
		return
	}
	defer func() { conv.close() }()
	if err := s.makeSlots(d, conv, outW, outH); err != nil {
		endErr = err
		return
	}
	defer s.freeSlots()

	s.pk = newPacketizer(s.o.MTU)
	s.pacer = newPacer(s.o.Publish, s.bitrate.Load())
	s.pacer.enter = func() func() { return streamThread("Games") }
	enc, err := newEncoder(d, outW, outH, fps, int(s.bitrate.Load()/1000), s.temporalLayers(fps), s.onFrame)
	if err != nil {
		endErr = fmt.Errorf("encoder: %w", err)
		return
	}
	s.enc.Store(&encRef{enc})
	s.noteEncodeMode(enc)
	defer func() {
		e := s.cur()
		e.drain(time.Second)
		s.closeEncoder(e)
	}()
	s.pacer.start()
	defer s.pacer.close()
	s.mu.Lock()
	s.st.Width, s.st.Height, s.st.FPS, s.st.Lowered = outW, outH, fps, lad.lowered()
	s.st.SourceWidth, s.st.SourceHeight = int(c.contentW), int(c.contentH)
	s.st.Encoder, s.st.Adapter, s.st.Hardware, s.st.TemporalLayers = enc.label(), d.adapterName, true, enc.layerCount()
	s.mu.Unlock()
	started = true
	ready <- nil
	gpuStop := make(chan struct{})
	defer close(gpuStop)
	go s.watchGPU(gpuStop)

	start := time.Now()
	s.base = qpcNow()
	clock := newFrameClock(fps, start)
	beat := time.NewTimer(time.Until(clock.next))
	defer beat.Stop()
	check := time.NewTicker(time.Second)
	defer check.Stop()
	// a frame that finds the encoder busy waits for it to ask for the next one
	waiting := false
	wasMinimized := false
	// change moves the stream to another level: a new encoder (switchEncoder) and, for a new size, new NV12 frames.
	// The first frame of the new level is a keyframe.
	change := func(l Level, why string) error {
		w, h := outputSize(int(c.contentW), int(c.contentH), l.Width, l.Height)
		if w == outW && h == outH && l.FPS == fps {
			return nil // the picture is smaller than both levels
		}
		took := time.Now()
		kbps, layers := int(s.bitrate.Load()/1000), s.temporalLayers(l.FPS)
		err := s.switchEncoder(func() error {
			if w == outW && h == outH {
				s.mu.Lock()
				for i := range s.slots {
					s.slots[i].busy = false // what the encoder held is let go
				}
				s.mu.Unlock()
				return nil
			}
			s.freeSlots()
			conv.close()
			var err error
			if conv, err = newConverter(d, uint32(c.poolW), uint32(c.poolH), uint32(w), uint32(h), false); err != nil {
				return fmt.Errorf("video processor: %w", err)
			}
			return s.makeSlots(d, conv, w, h)
		}, func() (frameEncoder, error) { return newEncoder(d, w, h, l.FPS, kbps, layers, s.onFrame) })
		if err != nil {
			return err
		}
		outW, outH, fps, waiting = w, h, l.FPS, false
		clock = newFrameClock(fps, time.Now())
		beat.Reset(time.Until(clock.next))
		s.mu.Lock()
		s.st.Width, s.st.Height, s.st.FPS, s.st.TemporalLayers = outW, outH, fps, s.cur().layerCount()
		// the quantiser of the old level says nothing of the new one
		s.qp, s.st.QPAvg, s.st.QPMax = qpTiming{}, 0, 0
		s.mu.Unlock()
		if s.o.OnLevel != nil {
			s.o.OnLevel(Level{Width: w, Height: h, FPS: fps, Kbps: l.Kbps}, why+", "+time.Since(took).Round(time.Millisecond).String())
		}
		return nil
	}
	send := func(now time.Time) {
		sent, err := s.send(d, conv, c)
		if err != nil {
			endErr = err
		}
		waiting = !sent
		if sent {
			clock.sent(now)
		}
	}
	for endErr == nil {
		select {
		case <-s.stop:
			return
		case <-c.arrived():
			wasNew := c.latestNew
			got, resized, err := c.next()
			if err != nil {
				endErr = fmt.Errorf("capture: %w", err)
				break
			}
			s.superseded(got, wasNew)
			if resized {
				// the window changed size: the picture keeps the stream's size, scaled to fit
				conv.close()
				if conv, err = newConverter(d, uint32(c.poolW), uint32(c.poolH), uint32(outW), uint32(outH), false); err != nil {
					endErr = fmt.Errorf("video processor: %w", err)
					break
				}
				if err := s.remakeViews(conv); err != nil {
					endErr = err
					break
				}
				s.mu.Lock()
				s.st.SourceWidth, s.st.SourceHeight = int(c.contentW), int(c.contentH)
				s.mu.Unlock()
			}
			if s.arrived(got, clock) {
				send(time.Now())
			}
		case now := <-beat.C:
			if s.beaten(now, clock) {
				send(now)
			}
			beat.Reset(time.Until(clock.next))
		case <-s.cur().askedChan():
			if waiting {
				send(time.Now())
			}
		case now := <-check.C:
			s.rollSteps(now)
			minimized, goneErr := checkSource(tg, systemProbes)
			if minimized != wasMinimized {
				wasMinimized = minimized
				if s.o.OnMinimized != nil {
					s.o.OnMinimized(minimized)
				}
			}
			switch {
			case goneErr != nil:
				endErr = goneErr
			case d.removed() != nil:
				endErr = fmt.Errorf("the graphics driver reset: %w", d.removed())
			case s.cur().failed() != nil:
				endErr = fmt.Errorf("encoder: %w", s.cur().failed())
			}
			if endErr != nil {
				break
			}
			if hz := refreshRate(tg); hz > 0 {
				sourceHz = hz // the monitor's mode changed, or the window moved to another one
			}
			lad.follow(top.FPS, sourceHz, s.viewerRates())
			if l, why, ok := s.stepLadder(lad, now); ok {
				if err := change(l, why); err != nil {
					endErr = err
				}
			}
			s.mu.Lock()
			s.st.Lowered = lad.lowered()
			s.mu.Unlock()
		}
	}
}

// streamLadder is the ladder a running stream steps once a second. A type of its own: the loop cannot step one made
// without the switches.
type streamLadder struct{ *ladder }

// startLadder is the ladder of this stream, as its switches have it.
func (s *Stream) startLadder(top Level) streamLadder {
	return streamLadder{newStreamLadder(top, s.o.Levels)}
}

// stepLadder gives the ladder the quantiser of the last second and the rate now, and reports the level to change to.
func (s *Stream) stepLadder(lad streamLadder, now time.Time) (Level, string, bool) {
	s.mu.Lock()
	avgQP := s.st.QPAvg
	s.mu.Unlock()
	lad.quantiser(avgQP, now)
	return lad.next(int(s.bitrate.Load()/1000), now)
}

// arrived counts the frames a FrameArrived event brought (got of them) and says whether a frame
// goes out now, for a beat that was owed.
func (s *Stream) arrived(got int, clock *frameClock) bool {
	if got <= 0 {
		return false
	}
	s.mu.Lock()
	s.st.Captured += uint64(got)
	s.mu.Unlock()
	return clock.captured()
}

// beaten counts a beat that sends only a repeat of a still picture and says whether a frame goes
// out now: for the beat, or because a keyframe was asked for.
func (s *Stream) beaten(now time.Time, clock *frameClock) bool {
	beat := clock.beat(now)
	if beat && clock.repeat {
		s.mu.Lock()
		s.st.Repeats++
		s.mu.Unlock()
	}
	return beat || s.wantKey.Load() || s.wantRec.Load()
}

// makeSlots creates the nv12Slots NV12 frames of w x h and their render target views on conv. The
// encoder-bind flag is tried first; drivers that do not know it get frames without it.
func (s *Stream) makeSlots(d *device, conv *converter, w, h int) error {
	for i := range s.slots {
		desc := texture2DDesc{Width: uint32(w), Height: uint32(h), Format: dxgiFormatNV12, BindFlags: d3d11BindRenderTarget | d3d11BindVideoEncoder}
		tex, err := d.texture(desc)
		if err != nil {
			desc.BindFlags = d3d11BindRenderTarget // older drivers do not know the encoder flag
			if tex, err = d.texture(desc); err != nil {
				return fmt.Errorf("NV12 frame: %w", err)
			}
		}
		s.slots[i].tex = tex
	}
	return s.remakeViews(conv)
}

// remakeViews makes the render target views of the NV12 frames again on a new converter (the source
// window changed size; the frames keep the stream's size).
func (s *Stream) remakeViews(conv *converter) error {
	for i := range s.slots {
		view, err := conv.outputView(s.slots[i].tex)
		if err != nil {
			return fmt.Errorf("NV12 frame: %w", err)
		}
		release(s.slots[i].view)
		s.slots[i].view = view
	}
	return nil
}

// freeSlots releases the NV12 frames and their views.
func (s *Stream) freeSlots() {
	for i := range s.slots {
		release(s.slots[i].view)
		release(s.slots[i].tex)
		s.slots[i] = nv12Slot{}
	}
}

// ptsOf is the time of the frame that goes out now: when its picture was drawn, on the capture's
// clock, so a viewer plays frames at the pace the screen showed them. The time a frame went to the
// encoder strays from that by a few milliseconds (the beat, waits for the encoder), which at 144
// fps is most of a frame: the viewer's player took such frames for late, threw ~15 of them away
// every few seconds and asked for a keyframe. A repeat of a still picture takes the time it goes
// out. Always after the last one.
func (s *Stream) ptsOf(c *wgcCapture) time.Duration {
	at := qpcNow()
	if c.latestNew {
		at = c.latestAt
	}
	return max(at-s.base, s.lastPts+100*time.Microsecond)
}

// send converts the newest picture into a free NV12 frame and hands it to the encoder. It reports
// false when the encoder is still busy: the picture goes as soon as the encoder asks for one.
func (s *Stream) send(d *device, conv *converter, c *wgcCapture) (bool, error) {
	busyFrom := time.Now()
	defer func() { s.timing.addBusy(time.Since(busyFrom)) }()
	s.mu.Lock()
	slot := -1
	for i := range s.slots {
		if !s.slots[i].busy {
			slot = i
			break
		}
	}
	if slot < 0 || !s.cur().ready() {
		s.st.Skipped++
		s.mu.Unlock()
		return false, nil
	}
	pts := s.ptsOf(c)
	s.slots[slot].busy, s.slots[slot].pts = true, pts
	sl := s.slots[slot]
	s.mu.Unlock()
	convFrom := time.Now()
	if err := conv.convert(c.latest, c.contentW, c.contentH, sl.view); err != nil {
		return false, fmt.Errorf("video processor: %w", err)
	}
	d.flush()
	s.timing.addConvert(time.Since(convFrom))
	s.wantRec.Store(false)
	key := s.wantKey.Swap(false)
	encFrom := time.Now()
	if err := s.cur().encode(sl.tex, pts, key); err != nil {
		s.mu.Lock()
		s.slots[slot].busy = false
		s.mu.Unlock()
		return false, fmt.Errorf("encoder: %w", err)
	}
	s.timing.addEncode(time.Since(encFrom))
	s.lastPts, c.latestNew = pts, false
	return true, nil
}

// noteEncodeMode puts the encoder and its mode, with the reason of a synchronous fallback, into the stats (CAPTURE-FIX-3c).
func (s *Stream) noteEncodeMode(e frameEncoder) {
	mode := e.label()
	if nv, ok := e.(*nvEncoder); ok && nv.asyncNote != "" {
		mode += " · " + nv.asyncNote
	}
	s.mu.Lock()
	s.st.EncodeMode = mode
	s.mu.Unlock()
}

// superseded counts the frames a picture event overwrote before they were encoded: the event's extra frames, and
// the newest picture that was still waiting for the encoder (wasNew) (CAPTURE-FIX-3).
func (s *Stream) superseded(got int, wasNew bool) {
	n := 0
	if got > 1 {
		n += got - 1
	}
	if wasNew && got > 0 {
		n++
	}
	if n == 0 {
		return
	}
	s.mu.Lock()
	s.st.Superseded += uint64(n)
	s.mu.Unlock()
}

// rollSteps publishes the last full second's send steps to the stats (CAPTURE-FIX-3); the loop calls it once a second.
func (s *Stream) rollSteps(now time.Time) {
	if st, ok := s.timing.Roll(now); ok {
		s.mu.Lock()
		s.st.Steps = st
		s.mu.Unlock()
	}
}

// temporalLayers is how many temporal layers an encoder at fps is asked for: Options.TemporalLayers,
// or by the frame rate and the switch (streamLayers).
func (s *Stream) temporalLayers(fps int) int {
	if s.o.TemporalLayers > 0 {
		return s.o.TemporalLayers
	}
	return streamLayers(fps)
}

// onFrame runs on the encoder's goroutine for every frame that comes out.
func (s *Stream) onFrame(f encodedFrame) {
	s.mu.Lock()
	for i := range s.slots {
		if s.slots[i].busy && s.slots[i].pts <= f.pts {
			s.slots[i].busy = false
		}
	}
	s.mu.Unlock()
	s.account(f, time.Now())
	ts := s.rtpOf(f.pts)
	if f.recovery {
		f.layer.rec, f.layer.base = true, s.rtpOf(f.base)
	}
	s.pk.frame(f.layered, f.data, ts, f.layer, f.keyframe, s.pacer.push)
}

// account counts a finished frame.
func (s *Stream) account(f encodedFrame, now time.Time) {
	s.timing.addOut(f.ready, f.took, f.depth)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.Encoded++
	s.st.EncodeSeconds += f.took.Seconds()
	if f.keyframe {
		s.st.noteKeyframe(len(f.data))
	}
	if avg, max, ok := s.qp.add(now, f.qp); ok {
		s.st.QPAvg, s.st.QPMax = avg, max
	}
}

// encRef holds the encoder in an atomic pointer.
type encRef struct{ frameEncoder }

// cur is the encoder now in use.
func (s *Stream) cur() frameEncoder {
	if r := s.enc.Load(); r != nil {
		return r.frameEncoder
	}
	return nil
}

// newEncoder opens the stream's encoder: the NVIDIA one called directly on a NVIDIA card where it opens,
// Media Foundation's otherwise (another vendor, an old driver, ECHOFOG_ENCODER=mft).
func newEncoder(d *device, w, h, fps, kbps, layers int, out func(encodedFrame)) (frameEncoder, error) {
	if nvencWanted() && d.adapterVendor == nvidiaVendor {
		if e, err := startNvEncoder(d, w, h, fps, kbps, layers, out); err == nil {
			return e, nil
		} else {
			slog.Warn("direct NVENC not used, falling back to Media Foundation", "err", err)
		}
	}
	return startMFEncoder(d, w, h, fps, kbps, layers, out)
}

// The two ways to open an encoder, as variables so a test can stand in for the hardware.
var (
	startNvEncoder = func(d *device, w, h, fps, kbps, layers int, out func(encodedFrame)) (frameEncoder, error) {
		e, err := newNvEncoder(d, w, h, fps, kbps, layers, out)
		if err != nil {
			return nil, err
		}
		return e, nil
	}
	startMFEncoder = func(d *device, w, h, fps, kbps, layers int, out func(encodedFrame)) (frameEncoder, error) {
		e, err := newMFEncoder(d, w, h, fps, kbps, encoderQuality, layers, out)
		if err != nil {
			return nil, err
		}
		return e, nil
	}
)
