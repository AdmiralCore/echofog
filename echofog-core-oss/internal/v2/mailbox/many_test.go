package mailbox

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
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
		"wait of 121 s":  func(m *FetchManyFrame) { m.Wait = 121 },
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
	for _, n := range []int{1, 5, QueueSize - 1, QueueSize + 1} {
		raw := Items{Req: 1, Items: []Item{{ID: []byte{1}, Queue: make([]byte, n)}}}.Append(nil)
		if _, err := ParseItems(raw); !errors.Is(err, ErrBadFrame) {
			t.Errorf("a queue of %d bytes: %v", n, err)
		}
	}
	// the field may be absent, not present and empty
	empty := pbBytes(pbUint(nil, 1, 1), 2, append(pbBytes(nil, 1, []byte{1}), 0x22, 0x00))
	if _, err := ParseItems(empty); !errors.Is(err, ErrBadFrame) {
		t.Errorf("an empty queue field: %v", err)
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

// The answer to FETCH_MANY names every queue the relay does not know, beside the items of the others.
func TestItemsNameTheUnknownQueues(t *testing.T) {
	ids := func(n int) (out [][]byte) {
		for i := range n {
			out = append(out, bytes.Repeat([]byte{byte(i + 1)}, QueueSize))
		}
		return out
	}
	in := Items{Req: 3, Items: []Item{{ID: []byte{1}, Blob: []byte("x"), Queue: bytes.Repeat([]byte{200}, QueueSize)}}, Unknown: ids(MaxManyQueues)}
	got, err := ParseItems(in.Append(nil))
	if err != nil || len(got.Items) != 1 || len(got.Unknown) != MaxManyQueues || !bytes.Equal(got.Unknown[63], in.Unknown[63]) {
		t.Fatalf("%d unknown, %v", len(got.Unknown), err)
	}
	old, err := ParseItems(Items{Req: 3}.Append(nil))
	if err != nil || old.Unknown != nil {
		t.Fatalf("%+v %v", old, err)
	}
	for name, u := range map[string][][]byte{
		"65 queues":      ids(MaxManyQueues + 1),
		"a short ID":     {make([]byte, QueueSize-1)},
		"a long ID":      {make([]byte, QueueSize+1)},
		"the same twice": {ids(1)[0], ids(1)[0]},
	} {
		if _, err := ParseItems(Items{Req: 3, Unknown: u}.Append(nil)); !errors.Is(err, ErrBadFrame) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A reader in standby asks for a long wait and the relay holds it that long, past its ordinary FetchWait of 30 s.
func TestTheRelayHoldsAPollOfStandbyLongerThanThirtySeconds(t *testing.T) {
	clock := time.Unix(1793664000, 0)
	f := newFixture(t, func(c *Config) {
		c.Now = func() time.Time { return clock }
		c.After = func(d time.Duration) <-chan time.Time {
			clock = clock.Add(d)
			fired := make(chan time.Time, 1)
			fired <- clock
			return fired
		}
	})
	p := f.peer(1)
	f.create(t, p, 0, false, 0)
	for ask, held := range map[time.Duration]time.Duration{
		115 * time.Second: 115 * time.Second, 30 * time.Second: 30 * time.Second, time.Hour: MaxStandbyWait,
	} {
		from := clock
		_, err := f.srv.FetchMany(context.Background(), p, FetchManyFrame{Req: 2, Max: 10, Wait: uint32(ask / time.Second),
			Queues: []QueueProof{{Queue: f.queue, Auth: signFor(t, f.signer, OpFetch, p.SID, f.queue, 2)}}})
		if err != nil {
			t.Fatal(err)
		}
		if got := clock.Sub(from); got != held {
			t.Errorf("a poll of %v was held for %v, want %v", ask, got, held)
		}
	}
}
