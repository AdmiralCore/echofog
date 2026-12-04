//go:build windows

package nativecap

// streamPrioEnv is the switch of the stream's priorities (E30-GPU-PRIO-1): "1" asks for them, anything else, or
// nothing, leaves the scheduling as Windows gives it.
const streamPrioEnv = "ECHOFOG_STREAM_PRIO"

// prioCalls are the questions put to Windows; the tests put their own in.
type prioCalls struct {
	gpuThread    func(d *device, priority int32) error
	processClass func(class int32) (previous int32, err error)
	mmcss        func(task string) (revert func(), err error)
}

var prioOS prioCalls

// raiseStreamGPU asks for a higher GPU scheduling priority for the stream's device and the process, and returns what
// takes it back.
func raiseStreamGPU(d *device) (restore func()) { return func() {} }

// streamThread asks the multimedia class scheduler to treat the calling goroutine's thread as one of the task, and
// returns what takes it back; the goroutine stays on its thread between the two.
func streamThread(task string) (restore func()) { return func() {} }

// forgetRefusals lets the next refusal of each kind be told again, and forgets who raised the class.
func forgetRefusals() {}
