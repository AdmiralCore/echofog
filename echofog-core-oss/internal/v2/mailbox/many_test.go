package mailbox

import (
	"bytes"
	"errors"
	"testing"
)

func manyFrame(n int) FetchManyFrame {
	m := FetchManyFrame{Req: 7, Max: 100, Wait: 30}
	for i := range n {
		m.Queues = append(m.Queues, QueueProof{Queue: bytes.Repeat([]byte{byte(i + 1)}, QueueSize),
			After: bytes.Repeat([]byte{2}, ItemSize), Auth: bytes.Repeat([]byte{3}, 64)})
	}
	return m
}

func TestFetchManyFrame(t *testing.T) {
	m := manyFrame(MaxManyQueues)
	raw := m.Append(nil)
	if max := FrameMax(FrameFetchMany); max < len(raw) {
		t.Fatalf("the frame limit %d is below a full frame of %d bytes", max, len(raw))
	}
	got, err := ParseFetchMany(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Req != 7 || got.Max != 100 || got.Wait != 30 || len(got.Queues) != MaxManyQueues ||
		!bytes.Equal(got.Queues[63].Queue, m.Queues[63].Queue) || !bytes.Equal(got.Queues[63].Auth, m.Queues[63].Auth) ||
		!bytes.Equal(got.Append(nil), raw) {
		t.Fatalf("%+v", got)
	}
	bad := map[string]func(m *FetchManyFrame){
		"65 queues":      func(m *FetchManyFrame) { m.Queues = manyFrame(MaxManyQueues + 1).Queues },
		"no queue":       func(m *FetchManyFrame) { m.Queues = nil },
		"wait of 31 s":   func(m *FetchManyFrame) { m.Wait = 31 },
		"short queue":    func(m *FetchManyFrame) { m.Queues[0].Queue = m.Queues[0].Queue[:15] },
		"no proof":       func(m *FetchManyFrame) { m.Queues[0].Auth = nil },
		"long proof":     func(m *FetchManyFrame) { m.Queues[0].Auth = make([]byte, 129) },
		"long cursor":    func(m *FetchManyFrame) { m.Queues[0].After = make([]byte, ItemSize+1) },
		"the same queue": func(m *FetchManyFrame) { m.Queues[1].Queue = m.Queues[0].Queue },
	}
	for name, f := range bad {
		m := manyFrame(2)
		f(&m)
		if _, err := ParseFetchMany(m.Append(nil)); !errors.Is(err, ErrBadFrame) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestItemsNameTheirQueue(t *testing.T) {
	q := bytes.Repeat([]byte{5}, QueueSize)
	raw := Items{Req: 1, Items: []Item{{ID: []byte{1}, Blob: []byte("x"), Stored: 9, Queue: q}}}.Append(nil)
	got, err := ParseItems(raw)
	if err != nil || len(got.Items) != 1 || !bytes.Equal(got.Items[0].Queue, q) || got.Items[0].Stored != 9 {
		t.Fatalf("%+v %v", got, err)
	}
	// an answer to FETCH, as before
	old, err := ParseItems(Items{Req: 1, Items: []Item{{ID: []byte{1}, Blob: []byte("x"), Stored: 9}}}.Append(nil))
	if err != nil || old.Items[0].Queue != nil {
		t.Fatalf("%+v %v", old, err)
	}
	long := Items{Req: 1, Items: []Item{{ID: []byte{1}, Queue: make([]byte, QueueSize+1)}}}.Append(nil)
	if _, err := ParseItems(long); !errors.Is(err, ErrBadFrame) {
		t.Fatalf("long queue: %v", err)
	}
}

func TestExternalStatusNamesTheThreeRefusals(t *testing.T) {
	for in, want := range map[uint32]uint32{
		StatusStored: StatusStored, StatusUnknownQueue: StatusUnknownQueue, StatusFull: StatusFull, StatusTooLarge: StatusTooLarge,
		StatusPowRequired: StatusBadPow, StatusRefused: StatusRefused, StatusRelayUnreachable: StatusRefused, 7: StatusRefused,
	} {
		if got := ExternalStatus(in); got != want {
			t.Errorf("status %d: %d, want %d", in, got, want)
		}
	}
}
