package node

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/services/call/bridge"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/transport"
)

// STREAM-METRICS-1a: the names the stream log reads (stream-log/2). A figure the core does not
// have is left out, never 0.
func TestStreamStatsDTOCarriesTheCoresFigures(t *testing.T) {
	d := call.StreamDiag{
		StreamCounters: media.StreamCounters{UnitsSent: 200, ParitySent: 30, LostUnits: 4},
		Own:            true, SendKbps: 5000,
		KeyframesAsked: 3, AudioSent: 50, AudioDelivered: 40, AudioDropped: 2, Incomplete: 5,
		Rx:     &media.StreamRx{Packets: 900, Bytes: 990000, Duplicates: 3, Reordered: 7, JitterMs: 4.25, AssembleP50Ms: 10, AssembleP95Ms: 100},
		Bridge: &bridge.Counters{Units: 600, Dropped: 1, Restarts: 2},
		Usage:  call.Usage{CPUPct: 37.5, HasCPU: true, MemBytes: 200 << 20},
		Regulator: &call.RegulatorDiag{TargetKbps: 5000, PresetKbps: 12000, CarriedKbps: 6000, Step: 2, State: "backoff",
			CutReason: "carried", AppLimited: false, EncOutKbps: 4800, Viewers: 1},
		Link: &call.LinkDiag{HasPath: true, Path: transport.PathInfo{ID: 2, Kind: "relay", RTT: 90 * time.Millisecond,
			MinRTT: 60 * time.Millisecond, HasCarrier: true, CwndBytes: 125000, InflightBytes: 700, QuicLost: 9,
			Queue: 4, QueuePeak: 80, DropFull: 5, DropAged: 6, DropRecv: 1, Carrier: "reality2-quic"},
			CwndKbps: 20000, MaxBurst: 42, PortQueue: 3, PortQueueMax: 900,
			HasDrops: true, Drops: transport.LinkDrops{Port: 11, Session: 12, Carrier: 13, Rate: 14},
			ClockCorrection: -250 * time.Millisecond},
	}
	got := fields(t, streamStatsDTO(d, 3))
	want := map[string]any{
		"targetKbps": 5000.0, "presetKbps": 12000.0, "carriedKbps": 6000.0, "step": 2.0, "state": "backoff", "cutReason": "carried",
		"appLimited": false, "encOutKbps": 4800.0, "viewers": 1.0, "sendKbps": 5000.0,
		"path": "relay", "carrier": "reality2-quic", "pathId": 2.0, "rttMs": 90.0, "rttMinMs": 60.0, "cwndKbps": 20000.0, "inflight": 700.0, "quicLost": 9.0,
		"muxQueue": 4.0, "muxQueueMax": 80.0, "muxDropFull": 5.0, "muxDropAged": 6.0, "maxBurst": 42.0,
		"portQueue": 3.0, "portQueueMax": 900.0, "portDroppedIn": 11.0, "sessionDroppedIn": 12.0, "rateDroppedIn": 14.0,
		// what could not go: no path, and the path's queue; what had no room coming in
		"netDroppedOut": 14.0, "netDroppedIn": 27.0,
		"fecPct": 15.0, "fecPackets": 30.0, "lostFinal": 4.0, "clockCorrMs": -250.0,
		"keyframeRequests": 3.0, "audSent": 50.0, "audDelivered": 40.0, "audDropped": 2.0, "incomplete": 5.0,
		"rxPackets": 900.0, "rxBytes": 990000.0, "rxDup": 3.0, "rxReordered": 7.0, "rxJitterMs": 4.25,
		"assembleMsP50": 10.0, "assembleMsP95": 100.0, "bridgeRtp": 600.0, "bridgeDropped": 1.0, "bridgeRestarts": 2.0,
		"cpuPct": 37.5, "memMB": 200.0, "nackRepaired": 0.0, "lateAfterGiveUp": 0.0,
	}
	for k, v := range want {
		assert.Equal(t, v, got[k], k)
	}
	for _, k := range []string{"fbKbps", "fbLoss", "fbDelayMs", "fbStep"} {
		assert.NotContains(t, got, k, "an own stream reports nothing up")
	}
}

func TestStreamStatsDTOLeavesOutWhatTheCoreDoesNotHave(t *testing.T) {
	d := call.StreamDiag{SentFeedback: &media.Feedback{Level: media.PathHeavy, Kbps: 700, Loss: 0.11, DelayMs: 120},
		Link: &call.LinkDiag{}}
	got := fields(t, streamStatsDTO(d, 0))
	for _, k := range []string{"targetKbps", "state", "cutReason", "viewers", "appLimited", "path", "carrier", "rttMs", "cwndKbps", "muxQueue",
		"portDroppedIn", "fecPct", "clockCorrMs", "encOutKbps", "rxPackets", "assembleMsP50", "bridgeRtp", "cpuPct", "memMB"} {
		assert.NotContains(t, got, k)
	}
	assert.Equal(t, 700.0, got["fbKbps"])
	assert.Equal(t, 11.0, got["fbLoss"], "percent")
	assert.Equal(t, 120.0, got["fbDelayMs"])
	assert.Equal(t, 3.0, got["fbStep"])
}

func fields(t *testing.T, v any) map[string]any {
	b, err := json.Marshal(v)
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(b, &out))
	return out
}

// PIC-KF-0: the node's key picture requests by reason reach the window under their own names.
func TestStreamStatsDTOCarriesTheKeyframeAsksByReason(t *testing.T) {
	d := call.StreamDiag{Own: true, KeyAsks: call.KeyframeAsks{Viewer: 3, Rewind: 30, User: 1}}
	got := fields(t, streamStatsDTO(d, 0))
	assert.Equal(t, 3.0, got["keyAskViewer"])
	assert.Equal(t, 30.0, got["keyAskRewind"])
	assert.Equal(t, 1.0, got["keyAskUser"])
}
