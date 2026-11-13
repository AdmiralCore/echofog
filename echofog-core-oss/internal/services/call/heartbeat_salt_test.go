package call

import (
	"bytes"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// A member heartbeat travels with the join_salt the coordinator admitted, not with the newest salt
// this member sent. A JOIN lost on the way rotates the salt but is never admitted; a heartbeat
// carrying that salt is dropped by the v2 bridge, and the member is taken for silent until the voice
// tree notices (part 1 acceptance, finding 2).
func TestMemberHeartbeatCarriesTheAdmittedJoinSalt(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	coord, member := nodes[0], nodes[1]

	member.cm.mu.Lock()
	admitted := append([]byte(nil), member.cm.activeRoom.JoinSalt...)
	member.cm.mu.Unlock()

	heartbeat := make(chan []byte, 16)
	m.mu.Lock()
	// Every JOIN from now on is lost: the member's salt rotates, but none is admitted.
	m.dropTo = func(from, to types.PeerID, kind transport.Kind, payload []byte) bool {
		if from != member.id || to != coord.id {
			return false
		}
		env, err := signaling.DecodeSignal(coord.cm.peekSignal(from, payload))
		return err == nil && env.Action == signaling.ActionJoin
	}
	m.tap = func(from, to types.PeerID, _ transport.Kind, payload []byte) {
		if from != member.id || to != coord.id {
			return
		}
		env, err := signaling.DecodeSignal(coord.cm.peekSignal(from, payload))
		if err != nil || env.Action != signaling.ActionMemberHeartbeat {
			return
		}
		var jp signaling.JoinPayload
		if decodePayload(env.Payload, &jp) != nil {
			return
		}
		select {
		case heartbeat <- jp.JoinSalt:
		default:
		}
	}
	m.mu.Unlock()

	// The answer to a join is lost: the room is still joined here, only the salt moved on.
	member.cm.mu.Lock()
	member.cm.sendJoinLocked(member.cm.activeRoom, member.cm.now())
	member.cm.mu.Unlock()

	select {
	case salt := <-heartbeat:
		if !bytes.Equal(salt, admitted) {
			t.Fatalf("the heartbeat carries %x, the admitted join salt is %x", salt, admitted)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the member sent no heartbeat")
	}
}
