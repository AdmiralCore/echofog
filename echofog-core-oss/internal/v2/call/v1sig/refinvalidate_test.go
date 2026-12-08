package v1sig

import (
	"bytes"
	"encoding/hex"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/v2/call"
	pb "github.com/echofog/echofog-core/internal/v2/call/pb"
)

// refGolden is the CallSignal of a ref_invalidate: action 33, payload field 36 {stream_id "s",
// after_ts, seen_ts as fixed32}, and the announcement's ref_recovery, field 11.
const (
	refGolden      = "0821a2020d0a017315f0ffffff1d07000000"
	announceSuffix = "5801"
)

func refBody(t testing.TB) []byte {
	t.Helper()
	m := &pb.CallSignal{Action: pb.Action_ACTION_REF_INVALIDATE, Payload: &pb.CallSignal_RefInvalidate{
		RefInvalidate: &pb.RefInvalidate{StreamId: "s", AfterTs: 0xfffffff0, SeenTs: 7}}}
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRefInvalidateBytes(t *testing.T) {
	if got := hex.EncodeToString(refBody(t)); got != refGolden {
		t.Fatalf("bytes %s, want %s", got, refGolden)
	}
	a := announce()
	a.RefRecovery = true
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(announceToPB(a))
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(b); got[len(got)-4:] != announceSuffix {
		t.Fatalf("announce ends %s, want %s", got[len(got)-4:], announceSuffix)
	}
	back, err := announceToV1(announceToPB(a))
	if err != nil || !back.RefRecovery {
		t.Fatalf("ref_recovery lost: %v %v", back.RefRecovery, err)
	}
}

// The whole signal fits the 200 bytes services.md 9.1 gives its datagram.
func TestRefInvalidateFitsItsDatagram(t *testing.T) {
	m, err := ToPB(envelope(t, signaling.ActionRefInvalidate, signaling.RefInvalidatePayload{
		StreamID: string(bytes.Repeat([]byte{'a'}, 64)), AfterTS: ^uint32(0), SeenTS: ^uint32(0)}))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := call.Encode(m, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > 200 {
		t.Fatalf("%d bytes", len(raw))
	}
}

func TestRefInvalidateRejects(t *testing.T) {
	for name, m := range map[string]*pb.CallSignal{
		"no payload":    {Action: pb.Action_ACTION_REF_INVALIDATE, Sender: sender[:], CallId: "c1"},
		"no stream id":  {Action: pb.Action_ACTION_REF_INVALIDATE, Sender: sender[:], CallId: "c1", Payload: &pb.CallSignal_RefInvalidate{RefInvalidate: &pb.RefInvalidate{AfterTs: 1}}},
		"other payload": {Action: pb.Action_ACTION_REF_INVALIDATE, Sender: sender[:], CallId: "c1", Payload: &pb.CallSignal_StreamId{StreamId: "s"}},
	} {
		if _, err := ToV1(m); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

func FuzzRefInvalidate(f *testing.F) {
	f.Add(refBody(f))
	f.Add([]byte{0x08, 0x21, 0xa2, 0x02, 0x00})
	f.Fuzz(func(t *testing.T, in []byte) {
		m := &pb.CallSignal{}
		if proto.Unmarshal(in, m) != nil {
			return
		}
		m.Action, m.Sender = pb.Action_ACTION_REF_INVALIDATE, sender[:]
		v1, err := ToV1(m)
		if err != nil {
			return
		}
		back, err := ToPB(v1)
		if err != nil {
			t.Fatalf("a mapped signal does not map back: %v", err)
		}
		a, b := m.GetRefInvalidate(), back.GetRefInvalidate()
		if a.GetAfterTs() != b.GetAfterTs() || a.GetSeenTs() != b.GetSeenTs() {
			t.Fatalf("timestamps changed: %v %v", a, b)
		}
	})
}
