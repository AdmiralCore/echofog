package node

import (
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
)

// StreamMetrics is what the core measures along a stream's way (the stream log's columns). Only the
// v2 core fills it, and a figure it does not have is left out: the log writes nothing there, not 0.
// Counters are totals; a figure named ...Max or maxBurst, and cutReason, cover the time since the
// statistics were last read.
type StreamMetrics struct {
	// the rate control of an own stream
	TargetKbps  *int    `json:"targetKbps,omitempty"`  // what the encoders may send
	PresetKbps  *int    `json:"presetKbps,omitempty"`  // what the presets ask for
	CarriedKbps *int    `json:"carriedKbps,omitempty"` // what a full path carried lately; 0: none known
	Step        *int    `json:"step,omitempty"`        // 0 clean, 1 hold, 2 mild, 3 heavy, 4 flood
	State       *string `json:"state,omitempty"`       // probe, hold, backoff, recover
	CutReason   *string `json:"cutReason,omitempty"`   // queue, loss, delay, carried; only when cut
	AppLimited  *bool   `json:"appLimited,omitempty"`  // the encoder does not fill the rate
	EncOutKbps  *int    `json:"encOutKbps,omitempty"`  // what the encoders produced
	Viewers     *int    `json:"viewers,omitempty"`

	// the path to the other end, and the connection it travels in
	Path        *string  `json:"path,omitempty"` // direct or relay
	PathID      *uint64  `json:"pathId,omitempty"`
	Carrier     *string  `json:"carrier,omitempty"` // noise3, reality2-quic, reality2-tcp, ws2
	RTTMs       *float64 `json:"rttMs,omitempty"`
	RTTMinMs    *float64 `json:"rttMinMs,omitempty"`
	CwndKbps    *int     `json:"cwndKbps,omitempty"`
	Inflight    *uint64  `json:"inflight,omitempty"` // bytes
	QUICLost    *uint64  `json:"quicLost,omitempty"` // packets
	MuxQueue    *int     `json:"muxQueue,omitempty"`
	MuxQueueMax *int     `json:"muxQueueMax,omitempty"`
	MuxDropFull *uint64  `json:"muxDropFull,omitempty"`
	MuxDropAged *uint64  `json:"muxDropAged,omitempty"`
	MaxBurst    *int     `json:"maxBurst,omitempty"` // datagrams within 10 ms

	// the node's own side
	PortQueue        *int    `json:"portQueue,omitempty"`
	PortQueueMax     *int    `json:"portQueueMax,omitempty"`
	PortDroppedIn    *uint64 `json:"portDroppedIn,omitempty"`
	SessionDroppedIn *uint64 `json:"sessionDroppedIn,omitempty"`
	RateDroppedIn    *uint64 `json:"rateDroppedIn,omitempty"`
	ClockCorrMs      *int64  `json:"clockCorrMs,omitempty"` // the call's clock minus the local one

	// repair
	FECPct     *float64 `json:"fecPct,omitempty"`     // parity units per 100 units of an own stream
	FECPackets *uint64  `json:"fecPackets,omitempty"` // parity units sent
	LostFinal  *uint64  `json:"lostFinal,omitempty"`  // units no resend and no parity brought

	// what came in of a watched stream, and its repair
	RxPackets        *uint64  `json:"rxPackets,omitempty"`
	RxBytes          *uint64  `json:"rxBytes,omitempty"`
	RxDup            *uint64  `json:"rxDup,omitempty"`
	RxReordered      *uint64  `json:"rxReordered,omitempty"`
	RxJitterMs       *float64 `json:"rxJitterMs,omitempty"`
	AssembleMsP50    *int     `json:"assembleMsP50,omitempty"` // since the last read
	AssembleMsP95    *int     `json:"assembleMsP95,omitempty"`
	NackRepaired     *uint64  `json:"nackRepaired,omitempty"`
	LateAfterGiveUp  *uint64  `json:"lateAfterGiveUp,omitempty"`
	Incomplete       *uint64  `json:"incomplete,omitempty"` // units that never had all fragments, all streams
	KeyframeRequests *uint64  `json:"keyframeRequests,omitempty"`
	KeyAskViewer     *uint64  `json:"keyAskViewer,omitempty"` // key pictures asked of the own encoder, by reason (PIC-KF-0)
	KeyAskRewind     *uint64  `json:"keyAskRewind,omitempty"`
	KeyAskUser       *uint64  `json:"keyAskUser,omitempty"`

	// the sound of the call, the bridge to the window, the process
	AudSent        *uint64  `json:"audSent,omitempty"`
	AudDelivered   *uint64  `json:"audDelivered,omitempty"`
	AudDropped     *uint64  `json:"audDropped,omitempty"`
	BridgeRTP      *uint64  `json:"bridgeRtp,omitempty"`
	BridgeDropped  *uint64  `json:"bridgeDropped,omitempty"`
	BridgeRestarts *uint64  `json:"bridgeRestarts,omitempty"`
	CPUPct         *float64 `json:"cpuPct,omitempty"` // of one core
	MemMB          *float64 `json:"memMB,omitempty"`

	// what this node last reported on a stream it watches
	FbKbps    *int     `json:"fbKbps,omitempty"`
	FbLoss    *float64 `json:"fbLoss,omitempty"` // percent
	FbDelayMs *int     `json:"fbDelayMs,omitempty"`
	FbStep    *int     `json:"fbStep,omitempty"`
}

func ptr[T any](v T) *T { return &v }

func millis(d time.Duration) *float64 { return ptr(float64(d.Microseconds()) / 1000) }

// streamStatsDTO is the statistics of a stream as the app reads them; noPath is the media the call
// transport had no path for.
func streamStatsDTO(d call.StreamDiag, noPath uint64) StreamStatsDTO {
	out := StreamStatsDTO{Own: d.Own, UnitsSent: d.UnitsSent, Delivered: d.Delivered, Lost: d.Lost, Nacked: d.Nacked,
		Retransmitted: d.Retransmitted, Recovered: d.Recovered, SendKbps: d.SendKbps, VideoSent: d.VideoSent,
		VideoDropped: d.VideoDropped, VideoFailed: d.VideoFailed, KeyframesServed: d.KeyframesServed, NetDroppedOut: noPath}
	x := &out.StreamMetrics
	x.LostFinal = ptr(d.LostUnits)
	x.NackRepaired, x.LateAfterGiveUp = ptr(d.NackRepaired), ptr(d.Late)
	x.Incomplete, x.KeyframeRequests = ptr(d.Incomplete), ptr(d.KeyframesAsked)
	x.KeyAskViewer, x.KeyAskRewind, x.KeyAskUser = ptr(d.KeyAsks.Viewer), ptr(d.KeyAsks.Rewind), ptr(d.KeyAsks.User)
	x.AudSent, x.AudDelivered, x.AudDropped = ptr(d.AudioSent), ptr(d.AudioDelivered), ptr(d.AudioDropped)
	if rx := d.Rx; rx != nil {
		x.RxPackets, x.RxBytes, x.RxDup, x.RxReordered = ptr(rx.Packets), ptr(rx.Bytes), ptr(rx.Duplicates), ptr(rx.Reordered)
		x.RxJitterMs = ptr(float64(int(rx.JitterMs*100+0.5)) / 100)
		x.AssembleMsP50, x.AssembleMsP95 = ptr(rx.AssembleP50Ms), ptr(rx.AssembleP95Ms)
	}
	if b := d.Bridge; b != nil {
		x.BridgeRTP, x.BridgeDropped, x.BridgeRestarts = ptr(b.Units), ptr(b.Dropped), ptr(b.Restarts)
	}
	if d.Usage.HasCPU {
		x.CPUPct = ptr(float64(int(d.Usage.CPUPct*10+0.5)) / 10)
	}
	if d.Usage.MemBytes > 0 {
		x.MemMB = ptr(float64(d.Usage.MemBytes >> 20))
	}
	if d.Own && d.UnitsSent > 0 {
		x.FECPackets = ptr(d.ParitySent)
		x.FECPct = ptr(float64(d.ParitySent) * 100 / float64(d.UnitsSent))
	}
	if r := d.Regulator; r != nil {
		x.TargetKbps, x.PresetKbps, x.CarriedKbps = ptr(r.TargetKbps), ptr(r.PresetKbps), ptr(r.CarriedKbps)
		x.Step, x.State, x.AppLimited = ptr(r.Step), ptr(r.State), ptr(r.AppLimited)
		x.EncOutKbps, x.Viewers = ptr(r.EncOutKbps), ptr(r.Viewers)
		if r.CutReason != "" {
			x.CutReason = ptr(r.CutReason)
		}
	}
	if fb := d.SentFeedback; fb != nil {
		x.FbKbps, x.FbDelayMs, x.FbStep = ptr(fb.Kbps), ptr(fb.DelayMs), ptr(int(fb.Level))
		x.FbLoss = ptr(float64(int(fb.Loss*1000+0.5)) / 10)
	}
	l := d.Link
	if l == nil {
		return out
	}
	if l.HasPath {
		p := l.Path
		x.Path, x.PathID, x.RTTMs, x.RTTMinMs = ptr(p.Kind), ptr(p.ID), millis(p.RTT), millis(p.MinRTT)
		x.MuxQueue, x.MuxQueueMax = ptr(p.Queue), ptr(p.QueuePeak)
		if p.Carrier != "" {
			x.Carrier = ptr(p.Carrier)
		}
		x.MuxDropFull, x.MuxDropAged = ptr(p.DropFull), ptr(p.DropAged)
		out.NetDroppedOut += p.DropFull + p.DropAged
		out.NetDroppedIn += p.DropRecv
		if p.HasCarrier {
			x.CwndKbps, x.Inflight, x.QUICLost = ptr(l.CwndKbps), ptr(p.InflightBytes), ptr(p.QuicLost)
		}
	}
	if l.HasDrops {
		x.PortDroppedIn, x.SessionDroppedIn, x.RateDroppedIn = ptr(l.Drops.Port), ptr(l.Drops.Session), ptr(l.Drops.Rate)
		x.PortQueue, x.PortQueueMax, x.MaxBurst = ptr(l.PortQueue), ptr(l.PortQueueMax), ptr(l.MaxBurst)
		x.ClockCorrMs = ptr(l.ClockCorrection.Milliseconds())
		out.NetDroppedIn += l.Drops.Rate + l.Drops.Session
	}
	return out
}
