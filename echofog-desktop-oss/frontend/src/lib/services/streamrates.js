// The rates of a stream over the time between two callService.tileStats snapshots: what the stats
// on a tile show and what a stream log records, worked out the same way for both.
//
// A counter the snapshot does not carry gives null (an empty cell in the log), never 0: a missing core
// field and a missing browser report are not a quiet second.

/** Fewer packets a second than this, with nothing lost, is a still picture: a shared screen sends
 *  only what changes, and the browser counts the wait for the next frame as a freeze. */
export const STILL_PACKETS = 100;

import { paceStats } from '../framepace.js';

/** At most this many captured frames a second, with repeats going out, is a screen that does not change. */
export const IDLE_CAPTURE_FPS = 2;

/** stillSecond(r): a second of a watched stream whose source sent little and the path lost nothing. */
export const stillSecond = (r) => (r.lostPkts || 0) + (r.gaps || 0) + (r.netIn || 0) === 0 && r.packets < STILL_PACKETS;

/** rates(a, b, own): per-second counts between snapshots a and b of one stream. */
export function rates(a, b, own) {
    const dt = (b.at - a.at) / 1000;
    const per = (x, y) => Math.max(0, Math.round(((y || 0) - (x || 0)) / dt));
    // null when the later snapshot does not carry the counter at all
    const perIf = (x, y) => (y == null ? null : per(x, y));
    const ab = a.browser || {}, bb = b.browser || {};
    const aa = a.audio || {}, ba = b.audio || {};
    const an = a.node || {}, bn = b.node || {};
    const haveB = bb.bytes != null;
    const r = {
        width: bb.width, height: bb.height, impl: bb.impl, hw: bb.hw, limit: bb.limit,
        mbps: haveB ? Math.max(0, ((bb.bytes - ab.bytes) * 8) / dt / 1e6) : null, // a restarted sender counts from 0
        // the app's own capture counts frames; the browser reports a rate
        captureFps: bb.captured != null ? per(ab.captured, bb.captured) : bb.captureFps != null ? Math.round(bb.captureFps) : null,
        repeatFps: bb.repeats != null ? perIf(ab.repeats, bb.repeats) : null, // frames the app's capture sent again because the screen stood still
        // CAPTURE-FIX-3b: frames overwritten before they were encoded, and the send steps of the last second (the app's own capture)
        supersededFps: bb.superseded != null ? perIf(ab.superseded, bb.superseded) : null,
        encodeAvgMs: bb.steps ? bb.steps.encodeAvgMs : null,
        encodeMaxMs: bb.steps ? bb.steps.encodeMaxMs : null,
        loopBusyPct: bb.steps ? bb.steps.loopBusyPct : null,
        // E30-ENC-LAT-1: the encoder's latency of the second, and the graphics card as the app read it
        encReadyP95Ms: bb.steps?.readyP95Ms ?? null,
        encReadyMaxMs: bb.steps?.readyMaxMs ?? null,
        encTakenMaxMs: bb.steps?.takenMaxMs ?? null,
        encDepthMax: bb.steps?.depthMax ?? null,
        gpuPState: bb.gpu?.pstate ?? null,
        gpuClockMHz: bb.gpu?.clockMHz ?? null,
        gpuMemMHz: bb.gpu?.memMHz ?? null,
        gpuVideoMHz: bb.gpu?.videoMHz ?? null,
        gpuEncPct: bb.gpu?.encPct ?? null,
        encodedFps: perIf(ab.encoded, bb.encoded),
        sentFps: perIf(ab.frames, bb.frames),
        receivedFps: perIf(ab.frames, bb.frames),
        // decoded by the browser (dec.fps); the frames shown are worked out below from the pace meter (shownFps)
        decFps: bb.decoded != null ? perIf(ab.decoded, bb.decoded) : null,
        shownFps: null,
        droppedFps: perIf(ab.dropped, bb.dropped),
        packets: perIf(ab.packets, bb.packets),
        lostPkts: perIf(ab.lost, bb.lost),
        // counts so far (the tile shows them) and what happened in this second (the log writes these)
        freezes: bb.freezes ?? null, freezeSec: bb.freezeSec ?? null, pli: bb.pli ?? null, nack: bb.nack ?? null,
        freezeEvents: bb.freezes != null ? Math.max(0, bb.freezes - (ab.freezes || 0)) : null,
        pliDelta: bb.pli != null ? Math.max(0, bb.pli - (ab.pli || 0)) : null,
        codecMs: bb.encoded || bb.decoded ? (((bb.codecTime || 0) - (ab.codecTime || 0)) * 1000) / Math.max(1, (bb.encoded || bb.decoded) - (ab.encoded || ab.decoded)) : null,
        bufferMs: bb.jbCount > ab.jbCount ? (((bb.jbDelay || 0) - (ab.jbDelay || 0)) * 1000) / (bb.jbCount - ab.jbCount) : null,
        units: perIf(own ? an.unitsSent : an.delivered, own ? bn.unitsSent : bn.delivered),
        gaps: perIf(an.lost, bn.lost), nacked: perIf(an.nacked, bn.nacked), fec: perIf(an.recovered, bn.recovered),
        retransmitted: perIf(an.retransmitted, bn.retransmitted),
        qDropped: perIf(an.videoDropped, bn.videoDropped), qFailed: perIf(an.videoFailed, bn.videoFailed),
        netOut: perIf(an.netDroppedOut, bn.netDroppedOut), netIn: perIf(an.netDroppedIn, bn.netDroppedIn),
        // sendKbps is the regulator's ceiling (the log's rate.cap); encOutKbps is what the encoder puts out
        sendKbps: bn.sendKbps ?? null, encOutKbps: bn.encOutKbps ?? null, keyframesServed: bn.keyframesServed ?? null,
        // PIC-KF-0: the IDR frames the encoder made and their size, and what the core asked for by reason
        encKeyframes: bb.keyframes != null ? perIf(ab.keyframes, bb.keyframes) : null,
        encKeyKB: bb.keyBytes != null ? Math.max(0, Math.round(((bb.keyBytes - (ab.keyBytes || 0)) / dt / 1000) * 10) / 10) : null,
        askViewer: perIf(an.keyAskViewer, bn.keyAskViewer), askRewind: perIf(an.keyAskRewind, bn.keyAskRewind),
        askUser: perIf(an.keyAskUser, bn.keyAskUser),
        // the core's regulator, path, queues and repair (STREAM-METRICS-1a); until the core sends them, null
        targetKbps: bn.targetKbps ?? null, carriedKbps: bn.carriedKbps ?? null, step: bn.step ?? null,
        state: bn.state ?? null, cutReason: bn.cutReason ?? null, viewers: bn.viewers ?? null,
        path: bn.path ?? null, rttMs: bn.rttMs ?? null, cwndKbps: bn.cwndKbps ?? null, inflight: bn.inflight ?? null,
        quicLost: perIf(an.quicLost, bn.quicLost),
        muxQueue: bn.muxQueue ?? null, muxQueueMax: bn.muxQueueMax ?? null,
        // the pacer's queue is the desktop's own capture (pacerDelayMs), the core's figure only if it has one
        paceQueueMs: b.pacerMs ?? bn.paceQueueMs ?? null, maxBurst: bn.maxBurst ?? null, fecPct: bn.fecPct ?? null,
        lostFinal: perIf(an.lostFinal, bn.lostFinal),
        portDropIn: perIf(an.portDroppedIn, bn.portDroppedIn),
        // the mux and the port by reason (sums of the core's counters), the port's queue
        muxDropFull: perIf(an.muxDropFull, bn.muxDropFull), muxDropAged: perIf(an.muxDropAged, bn.muxDropAged),
        sessionDroppedIn: perIf(an.sessionDroppedIn, bn.sessionDroppedIn), rateDroppedIn: perIf(an.rateDroppedIn, bn.rateDroppedIn),
        portQueue: bn.portQueue ?? null, portQueueMax: bn.portQueueMax ?? null,
        // the path and the receiver (the core's numbers; counters are made per second)
        // the core sends rxBytes (a total): the rate is the window's to work out; carrier is not in the core yet
        pathId: bn.pathId ?? null, carrier: bn.carrier ?? null, rttMinMs: bn.rttMinMs ?? null,
        rxKbps: bn.rxBytes != null ? Math.max(0, ((bn.rxBytes - (an.rxBytes || 0)) * 8) / dt / 1000) : null,
        rxPackets: perIf(an.rxPackets, bn.rxPackets), rxReordered: perIf(an.rxReordered, bn.rxReordered), rxDup: perIf(an.rxDup, bn.rxDup),
        rxJitterMs: bn.rxJitterMs ?? null, nackRepaired: perIf(an.nackRepaired, bn.nackRepaired),
        lateAfterGiveUp: perIf(an.lateAfterGiveUp, bn.lateAfterGiveUp), incomplete: perIf(an.incomplete, bn.incomplete),
        keyframeRequests: perIf(an.keyframeRequests, bn.keyframeRequests),
        assembleMsP50: bn.assembleMsP50 ?? null, assembleMsP95: bn.assembleMsP95 ?? null,
        // the feedback the sender got this second, and the sender's own counters
        fbKbps: bn.fbKbps ?? null, fbLoss: bn.fbLoss ?? null, fbDelayMs: bn.fbDelayMs ?? null, fbStep: bn.fbStep ?? null,
        fecPackets: perIf(an.fecPackets, bn.fecPackets), packetsOut: perIf(an.videoSent, bn.videoSent), // the core has no packetsOut: video fragments sent to peers
        audSent: perIf(an.audSent, bn.audSent), audDelivered: perIf(an.audDelivered, bn.audDelivered), audDropped: perIf(an.audDropped, bn.audDropped),
        bridgeRtp: perIf(an.bridgeRtp, bn.bridgeRtp), bridgeDropped: perIf(an.bridgeDropped, bn.bridgeDropped),
        bridgeRestarts: perIf(an.bridgeRestarts, bn.bridgeRestarts),
        cpuPct: bn.cpuPct ?? null, memMB: bn.memMB ?? null,
        // the sound, from the bridge's audio counters
        audOutKbps: ba.sentBytes != null ? Math.max(0, ((ba.sentBytes - (aa.sentBytes || 0)) * 8) / dt / 1000) : null,
        audInKbps: ba.recvBytes != null ? Math.max(0, ((ba.recvBytes - (aa.recvBytes || 0)) * 8) / dt / 1000) : null,
        audConcealPct: ba.totalSamples > (aa.totalSamples || 0) ? (100 * ((ba.concealed || 0) - (aa.concealed || 0))) / (ba.totalSamples - (aa.totalSamples || 0)) : null,
        audJbMs: ba.jbCount > (aa.jbCount || 0) ? (((ba.jbDelay || 0) - (aa.jbDelay || 0)) * 1000) / (ba.jbCount - (aa.jbCount || 0)) : null,
        audInsDecel: ba.insDecel != null ? perIf(aa.insDecel, ba.insDecel) : null,
        audRemAccel: ba.remAccel != null ? perIf(aa.remAccel, ba.remAccel) : null,
        audLevel: ba.level ?? null,
        // the display: the interval between frames and its jitter, from the video's inter-frame sums
        dispIntervalMs: null, dispJitterMs: null,
    };
    const n = bb.decoded != null ? (bb.decoded || 0) - (ab.decoded || 0) : 0;
    if (bb.interTotal != null && n > 0) {
        const dTot = (bb.interTotal || 0) - (ab.interTotal || 0);
        const dSq = (bb.interSq || 0) - (ab.interSq || 0);
        const mean = dTot / n;
        r.dispIntervalMs = mean * 1000;
        r.dispJitterMs = Math.sqrt(Math.max(0, dSq / n - mean * mean)) * 1000;
    }
    // the core says whether the sender is app-limited (a still screen: the output does not reach the target)
    r.appLimited = bn.appLimited == null ? null : bn.appLimited ? 1 : 0;
    r.still = !own && stillSecond(r) ? 1 : 0;
    r.bad = own ? (r.qDropped || 0) + (r.qFailed || 0) + (r.netOut || 0) > 0 : (r.lostPkts || 0) + (r.gaps || 0) + (r.netIn || 0) > 0 || ((bb.freezes || 0) > (ab.freezes || 0) && !r.still);
    // the own capture sends a picture that does not change every 100 ms: that is a still screen, not a stuck capture
    r.idle = own && r.captureFps != null && r.captureFps <= IDLE_CAPTURE_FPS && r.repeatFps > 0;
    // PIC-PACE-1: the shown frames and their evenness, from requestVideoFrameCallback; empty without it, in a hidden
    // window and in a still second (a source that sends nothing is not an uneven show)
    const sh = !own && a.show && b.show ? paceStats(a.show, b.show, { fps: b.nominalFps, hz: b.hz }) : null;
    const seen = sh && !b.hidden;
    r.shownFps = seen ? Math.round(sh.frames / dt) : null;
    r.decMs = seen ? sh.decMs : null;
    const pace = seen && !r.still ? sh : null;
    r.showP50 = pace ? pace.p50 : null; r.showP95 = pace ? pace.p95 : null; r.showP99 = pace ? pace.p99 : null;
    r.showMaxMs = pace ? pace.maxMs : null; r.showLongPct = pace ? pace.longPct : null; r.showStutters = pace ? pace.stutters : null;
    r.showPaceErrP95 = pace ? pace.paceErrP95 : null;
    r.showHz = !own && b.hz != null && !b.hidden ? Math.round(b.hz) : null;
    // the figure on the tile: the frames shown, or the decoded ones where the window cannot tell
    r.fps = own ? r.encodedFps : r.shownFps ?? r.decFps;
    // the encoder's quantiser (the app's own capture gives it when it can)
    r.encQp = bb.qpAvg != null ? bb.qpAvg : null;
    r.encQpMax = bb.qpMax != null ? bb.qpMax : null;
    return r;
}

/** nativeLimit(lowered): why the app's own capture goes out under the chosen quality, as the key of
 *  the line the window shows. */
export function nativeLimit(lowered) {
    return lowered === 'bitrate' ? 'bandwidth' : ['screens', 'source', 'quality'].includes(lowered) ? lowered : '';
}
