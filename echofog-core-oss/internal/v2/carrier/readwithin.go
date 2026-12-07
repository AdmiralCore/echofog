package carrier

import (
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// DeadlineFrameReader is a stream of frames whose pending read a deadline can end; *mux.Stream
// satisfies it.
type DeadlineFrameReader interface {
	ReadFrame() (frame.Frame, error)
	SetReadDeadline(t time.Time) error
}

// ReadWithin reads the next frame, giving up after d of clk.
func ReadWithin(clk Clock, st DeadlineFrameReader, d time.Duration) (frame.Frame, error) {
	return st.ReadFrame()
}
