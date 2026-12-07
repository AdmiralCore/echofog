package frame

import (
	"bytes"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

func rejectDevices(n int) []byte {
	return Reject{Reason: 1, Detail: "device-revoked", Devices: make([]byte, n)}.Append(nil)
}

// FuzzRejectDevices: the list a refusal brings is never longer than its limit, and what is read reads the same again.
func FuzzRejectDevices(f *testing.F) {
	f.Add(rejectDevices(100))
	f.Add(rejectDevices(MaxRejectDevices))
	f.Add(rejectDevices(MaxRejectDevices + 1))
	f.Add(protowire.AppendVarint(protowire.AppendTag(nil, 6, protowire.BytesType), 1<<62))
	f.Add(bytes.Repeat([]byte{0x32, 0x00}, 200))
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := ParseReject(b)
		if err != nil {
			return
		}
		if len(r.Devices) > MaxRejectDevices || len(r.Detail) > MaxRejectDetail {
			t.Fatalf("over the limit: devices %d, detail %d", len(r.Devices), len(r.Detail))
		}
		again, err := ParseReject(r.Append(nil))
		if err != nil || !bytes.Equal(again.Devices, r.Devices) || again.Detail != r.Detail {
			t.Fatalf("does not read the same again: %v", err)
		}
	})
}

// A list over the limit is refused without being copied.
func TestAnOverlongRejectDevicesIsNotCopied(t *testing.T) {
	long := rejectDevices(MaxRejectDevices + 1)
	var failed bool
	n := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if _, err := ParseReject(long); err == nil {
				failed = true
			}
		}
	}).AllocedBytesPerOp()
	if failed || n > 1024 {
		t.Fatalf("taken: %v; %d bytes allocated", failed, n)
	}
}
