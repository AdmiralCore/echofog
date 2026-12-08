package carrier

import (
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// DeadlineFrameReader is a stream of frames whose pending read a deadline can end; *mux.Stream
// satisfies it.
type DeadlineFrameReader interface {
	ReadFrame() (frame.Frame, error)
	SetReadDeadline(t time.Time) error
}

// ReadWithin reads the next frame, giving up after d of the injected clock. The transport has its
// own (real) deadline; the clock only decides when to ask for one.
func ReadWithin(clk Clock, st DeadlineFrameReader, d time.Duration) (frame.Frame, error) {
	var mu sync.Mutex
	finished := false
	tm := clk.AfterFunc(d, func() {
		mu.Lock()
		defer mu.Unlock()
		if !finished {
			_ = st.SetReadDeadline(time.Now()) // a stream that refuses is closed: the read has ended
		}
	})
	f, err := st.ReadFrame()
	tm.Stop()
	mu.Lock()
	finished = true
	if err == nil {
		_ = st.SetReadDeadline(time.Time{}) // as above
	}
	mu.Unlock()
	return f, err
}
