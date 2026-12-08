package carrier

import (
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

type oneTimer struct {
	d       time.Duration
	expire  func()
	stopped bool
}

func (c *oneTimer) Now() time.Time { return time.Time{} }
func (c *oneTimer) AfterFunc(d time.Duration, f func()) Timer {
	c.d, c.expire = d, f
	return c
}
func (c *oneTimer) Stop() bool { c.stopped = true; return true }

type scriptedReader struct {
	read      func() error
	deadlines []time.Time
}

func (r *scriptedReader) ReadFrame() (frame.Frame, error) { return frame.Frame{}, r.read() }
func (r *scriptedReader) SetReadDeadline(t time.Time) error {
	r.deadlines = append(r.deadlines, t)
	return nil
}

func TestReadWithinExpires(t *testing.T) {
	clk := &oneTimer{}
	timeout := errors.New("deadline")
	st := &scriptedReader{}
	st.read = func() error {
		if clk.expire == nil {
			return errors.New("no timer armed before the read")
		}
		clk.expire() // the peer stays silent for d
		return timeout
	}
	if _, err := ReadWithin(clk, st, time.Minute); !errors.Is(err, timeout) {
		t.Fatal(err)
	}
	if clk.d != time.Minute || len(st.deadlines) != 1 || st.deadlines[0].IsZero() {
		t.Fatalf("d %v, deadlines %v", clk.d, st.deadlines)
	}
}

func TestReadWithinInTime(t *testing.T) {
	clk := &oneTimer{}
	st := &scriptedReader{read: func() error { return nil }}
	if _, err := ReadWithin(clk, st, time.Minute); err != nil {
		t.Fatal(err)
	}
	if !clk.stopped {
		t.Fatal("the timer is left running")
	}
	clk.expire() // it fired as it was being stopped
	if len(st.deadlines) != 1 || !st.deadlines[0].IsZero() {
		t.Fatalf("a late timer must not cut the next read: %v", st.deadlines)
	}
}
