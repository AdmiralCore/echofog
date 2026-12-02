package call

import (
	"bytes"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/transport"
)

type droppingSender struct {
	media.FrameSender
	drops transport.LinkDrops
}

func (s *droppingSender) LinkDrops() transport.LinkDrops { return s.drops }

// The periodic media line says what the node itself dropped since the line before: without it the
// place where a call's video was lost could not be told (CALL-RELAY-2a).
func TestCallMediaStatsNameWhatTheLinksDropped(t *testing.T) {
	cm, room := pressureRoom(t)
	defer cm.mu.Unlock()
	var out bytes.Buffer
	cm.logger = slog.New(slog.NewTextHandler(&out, nil))
	sender := &droppingSender{FrameSender: cm.sender, drops: transport.LinkDrops{Port: 11, Session: 12, Carrier: 13, Rate: 14}}
	cm.sender = sender

	now := time.Now().Add(time.Hour)
	cm.statsTickLocked(room, now)
	for _, want := range []string{"link_port_dropped=11", "link_session_dropped=12", "link_carrier_lost=13", "link_rate_dropped=14"} {
		assert.Contains(t, out.String(), want)
	}

	out.Reset()
	// a session that closed took its counts with it: the sum may fall, the line must not wrap
	sender.drops = transport.LinkDrops{Port: 20, Session: 2, Carrier: 15, Rate: 14}
	cm.statsTickLocked(room, now.Add(statsLogInterval))
	for _, want := range []string{"link_port_dropped=9", "link_session_dropped=0", "link_carrier_lost=2", "link_rate_dropped=0"} {
		assert.Contains(t, out.String(), want)
	}
}
