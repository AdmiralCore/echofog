package node

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type eventLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *eventLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *eventLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// On the desktop it is the keeper that tells the runtime of a changed network (CALL-RELAY-2a,
// STREAM-METRICS-1a): the stream's log must get the event from that way too.
func TestV2KeepersNetworkChangeIsAStreamEvent(t *testing.T) {
	a := newV2Peer(t, "a")
	a.other = a
	out := &eventLog{}
	a.api.Logger = slog.New(slog.NewTextHandler(out, nil))
	a.start()
	require.NotNil(t, a.api.v2s)
	require.NotNil(t, a.api.v2s.keep)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	require.NoError(t, a.api.v2s.keep.cfg.networkChanged(ctx))
	assert.Regexp(t, `msg="Stream event" component=call event=network-changed`, out.String())
}
