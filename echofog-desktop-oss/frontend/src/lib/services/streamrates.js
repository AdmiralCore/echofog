// The rates of a stream over the time between two callService.tileStats snapshots: what the stats
// on a tile show and what a stream log records, worked out the same way for both.
//
// A counter the snapshot does not carry gives null (an empty cell in the log), never 0: a missing core
// field and a missing browser report are not a quiet second.

/** Fewer packets a second than this, with nothing lost, is a still picture: a shared screen sends
 *  only what changes, and the browser counts the wait for the next frame as a freeze. */
export const STILL_PACKETS = 100;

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
        encodedFps: perIf(ab.encoded, bb.encoded),
        sentFps: perIf(ab.frames, bb.frames),
        receivedFps: perIf(ab.frames, bb.frames),
        shownFps: perIf(ab.decoded, bb.decoded),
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
        sendKbps: bn.sendKbps ?? null, keyframes: bn.keyframesServed ?? null,
        // the core's regulator, path, queues and repair (STREAM-METRICS-1a); until the core sends them, null
        targetKbps: bn.targetKbps ?? null, carriedKbps: bn.carriedKbps ?? null, step: bn.step ?? null,
        state: bn.state ?? null, cutReason: bn.cutReason ?? null, viewers: bn.viewers ?? null,
        path: bn.path ?? null, rttMs: bn.rttMs ?? null, cwndKbps: bn.cwndKbps ?? null, inflight: bn.inflight ?? null,
        quicLost: perIf(an.quicLost, bn.quicLost),
        muxQueue: bn.muxQueue ?? null, muxQueueMax: bn.muxQueueMax ?? null,
        paceQueueMs: bn.paceQueueMs ?? null, maxBurst: bn.maxBurst ?? null, fecPct: bn.fecPct ?? null,
        lostFinal: perIf(an.lostFinal, bn.lostFinal),
        portDropIn: perIf(an.portDroppedIn, bn.portDroppedIn),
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
    r.fps = own ? r.encodedFps : r.shownFps;
    // the sender's rate that the encoder output reaches: under 70% of the target with an empty queue, the
    // encoder is not the limit (a still screen)
    r.appLimited = own && r.targetKbps > 0 && r.sendKbps != null ? (r.sendKbps < 0.7 * r.targetKbps && !(r.muxQueue > 0) ? 1 : 0) : null;
    r.still = !own && stillSecond(r) ? 1 : 0;
    r.bad = own ? (r.qDropped || 0) + (r.qFailed || 0) + (r.netOut || 0) > 0 : (r.lostPkts || 0) + (r.gaps || 0) + (r.netIn || 0) > 0 || ((bb.freezes || 0) > (ab.freezes || 0) && !r.still);
    return r;
}

/** nativeLimit(lowered): why the app's own capture goes out under the chosen quality, as the key of
 *  the line the window shows. */
export function nativeLimit(lowered) {
    return lowered === 'bitrate' ? 'bandwidth' : lowered === 'screens' || lowered === 'source' ? lowered : '';
}
