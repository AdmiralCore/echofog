// Stream logs: while one is on, a stream's stats are recorded once a second — the same numbers its
// tile shows — together with the call's log lines of that time and the events the window sees (a
// decision of the regulator, a change of path or ladder step, a freeze, a keyframe request). When it stops
// (by hand, or because the stream or the call ended) the log is put together for the dialog that saves
// it or sends it into a chat, in format echofog-stream-log/2 (streamlog2.js).
//
// It names nobody: peer IDs in the log lines become p1, p2…, IPs become "ip", the call's ID is left out.
// The window's browser counters describe the local bridge core<->window in v2 and are named bridge.*.

import { writable, get } from 'svelte/store';
import { App } from '../api.js';
import { callService, callState, videoStreams } from './call.service.js';
import { activeGroupCalls, activeId } from '../stores/chats.js';
import { rates } from './streamrates.js';
import { FORMAT, COLUMNS, rowOf, toObjects, summarize, renderLog, anonymizer, logLine, coreEvents } from './streamlog2.js';

const MAX_SECONDS = 3 * 3600;
const MAX_LOG_LINES = 4000;
const MAX_EVENTS = 4000;

/** Streams being recorded: streamId -> { startedAt, seconds } */
export const recordings = writable({});
/** The log that just finished, for the dialog: { streamId, own, why, summary, text, name, lines } */
export const finishedLog = writable(null);

const active = new Map(); // streamId -> recorder

/** Starts recording a stream of the current call; own is true for a stream this app sends. */
export function startRecording(streamId, own) {
    if (active.has(streamId)) return;
    const s = get(callState);
    const info = s.activeStreams.find((x) => x.streamId === streamId) || {};
    const groupCall = Object.entries(get(activeGroupCalls)).find(([, c]) => c.callId === s.callId);
    const rec = {
        own, started: Date.now(), prev: null, lastR: null, rows: [], events: [], busy: false, impl: '', hw: null, truncated: false,
        clockCorrMs: null,
        chatId: groupCall ? groupCall[0] : get(activeId), // the call's group chat, or the chat on screen
        streamId,
        stream: {
            own, mediaType: info.mediaType || '', quality: info.qualityId || '', width: info.width || 0, height: info.height || 0,
            fps: info.fps || 0, bitrate: info.bitrate || 0, mode: own && info.mediaType === 'screen' ? s.screenMode : undefined,
        },
        members: [s.members.length],
    };
    rec.timer = setInterval(() => tick(streamId, rec), 1000);
    active.set(streamId, rec);
    recordings.update((m) => ({ ...m, [streamId]: { startedAt: rec.started, seconds: 0 } }));
    tick(streamId, rec);
}

/** Stops recording a stream and puts its log together for the dialog. */
export function stopRecording(streamId, why = 'stopped') {
    const rec = active.get(streamId);
    if (!rec) return;
    clearInterval(rec.timer);
    active.delete(streamId);
    recordings.update((m) => {
        const { [streamId]: _, ...rest } = m;
        return rest;
    });
    buildLog(streamId, rec, why).then((log) => finishedLog.set(log));
}

const sec = (rec) => Math.round((Date.now() - rec.started) / 1000);

// the events of one second, against the last one: the decisions and changes a reader looks for
function eventsOf(rec, r, prev) {
    const t = sec(rec);
    const out = [];
    if (prev) {
        if (prev.path != null && r.path != null && prev.path !== r.path) out.push({ t, kind: 'path', from: prev.path, to: r.path });
        if (prev.step != null && r.step != null && prev.step !== r.step) out.push({ t, kind: 'step', from: prev.step, to: r.step });
        if (prev.cutReason !== r.cutReason && (r.cutReason || prev.cutReason)) {
            out.push({ t, kind: 'regulator', reason: r.cutReason || 'none', target: r.targetKbps ?? null, carried: r.carriedKbps ?? null });
        }
        if (prev.sysVisible !== r.sysVisible && r.sysVisible != null) out.push({ t, kind: 'window', visible: !!r.sysVisible });
        // the encoder changed (a restart, or the app switched to another one): the window sees it, the core does not write it
        if (prev.impl && r.impl && prev.impl !== r.impl) out.push({ t, kind: 'encoder-restart', from: prev.impl, to: r.impl });
    }
    if ((r.freezeEvents || 0) > 0 && !(prev && (prev.freezeEvents || 0) > 0)) out.push({ t, kind: 'freeze.start' });
    if (prev && (prev.freezeEvents || 0) > 0 && !(r.freezeEvents > 0)) out.push({ t, kind: 'freeze.end' });
    if ((r.pliDelta || 0) > 0) out.push({ t, kind: 'keyframe.request', n: r.pliDelta });
    const over = [['mux', r.netOut], ['mux.in', r.netIn], ['port', r.portDropIn], ['enc', r.qDropped]].filter(([, n]) => n > 0);
    if (over.length && !(prev && [prev.netOut, prev.netIn, prev.portDropIn, prev.qDropped].some((n) => n > 0))) {
        out.push({ t, kind: 'overflow', queues: over.map(([q, n]) => `${q}:${n}`).join(' ') });
    }
    return out;
}

async function tick(streamId, rec) {
    const s = get(callState);
    if (!s.inCall || !s.activeStreams.some((x) => x.streamId === streamId)) {
        stopRecording(streamId, s.inCall ? 'stream ended' : 'call ended');
        return;
    }
    if (rec.busy) return;
    rec.busy = true;
    try {
        const media = rec.own ? null : callService.streamFor(streamId, s, get(videoStreams));
        const snap = await callService.tileStats(streamId, media, rec.own);
        if (rec.prev && snap.at > rec.prev.at) {
            const r = rates(rec.prev, snap, rec.own);
            r.sysVisible = typeof document !== 'undefined' ? (document.visibilityState === 'visible' ? 1 : 0) : null;
            r.sysFocus = typeof document !== 'undefined' && document.hasFocus ? (document.hasFocus() ? 1 : 0) : null;
            r.sysNet = (typeof navigator !== 'undefined' && navigator.connection?.effectiveType) || null;
            // the core's clock correction for this side (merge: sender.clockCorrMs − viewer.clockCorrMs)
            if (typeof snap.node?.clockCorrMs === 'number') rec.clockCorrMs = snap.node.clockCorrMs;
            if (r.impl) rec.impl = r.impl;
            if (r.hw != null) rec.hw = r.hw;
            const t = sec(rec);
            rec.rows.push(rowOf(r));
            if (rec.rows.length > MAX_SECONDS) {
                rec.rows.shift();
                rec.truncated = true;
            }
            for (const e of eventsOf(rec, r, rec.lastR)) {
                if (rec.events.length < MAX_EVENTS) rec.events.push(e);
            }
            if (!rec.members.includes(s.members.length)) {
                rec.members.push(s.members.length);
                if (rec.members.length > 1 && rec.events.length < MAX_EVENTS) rec.events.push({ t, kind: 'viewers', n: s.members.length });
            }
            rec.lastR = r;
        }
        rec.prev = snap;
        recordings.update((m) => (m[streamId] ? { ...m, [streamId]: { startedAt: rec.started, seconds: rec.rows.length } } : m));
    } finally {
        rec.busy = false;
    }
}

// --- the log ---------------------------------------------------------------------------------

async function buildLog(streamId, rec, why) {
    const anon = anonymizer();
    let lines = [];
    let entries = [];
    try {
        entries = (await App.GetLogs(0)) || [];
        lines = entries
            .filter((e) => Date.parse(e.time) >= rec.started - 5000 && /^(ui-)?call/.test(e.attrs?.component || ''))
            .slice(-MAX_LOG_LINES)
            .map((e) => logLine(e, anon));
    } catch (_) { /* no logs: the numbers alone still help */ }
    // the window's events and the core's "Stream event" lines, one list in time order
    const events = [...rec.events, ...coreEvents(entries, rec.started, anon)].sort((x, y) => x.t - y.t).slice(0, MAX_EVENTS);
    let version = '';
    try { version = await App.AppVersion(); } catch (_) { /* an older app */ }

    const summary = summarize(toObjects(COLUMNS, rec.rows), { own: rec.own, nominalFps: rec.stream.fps || 30 });
    const started = new Date(rec.started);
    const head = {
        format: FORMAT,
        app: version,
        platform: navigator.platform || '',
        started: started.toISOString(),
        ended: why,
        streamId,
        clockCorrMs: rec.clockCorrMs,
        stream: rec.stream,
        members: rec.members,
        coder: { impl: rec.impl, hardware: rec.hw },
        truncated: rec.truncated,
        summary,
    };
    const text = renderLog({ head, rows: rec.rows, events, log: lines });

    const pad = (n) => String(n).padStart(2, '0');
    const name = `echofog-stream-${started.getFullYear()}-${pad(started.getMonth() + 1)}-${pad(started.getDate())}-${pad(started.getHours())}${pad(started.getMinutes())}${pad(started.getSeconds())}.json`;
    return { streamId, own: rec.own, why, chatId: rec.chatId, summary, head, text, name, lines: lines.length, events: events.length };
}

/** summaryText(log): a few lines to paste where a file does not fit. */
export function summaryText(log) {
    const s = log.summary, h = log.head;
    const st = h.stream;
    const m = s.metrics, tot = s.totals;
    const p50 = (k) => (m[k] ? m[k].p50 : '—');
    const out = [
        `EchoFog stream log — ${h.started} — ${s.seconds} s — ${log.own ? 'sending' : 'watching'} ${st.mediaType} ${st.quality}`.trim(),
        `app ${h.app || '?'} · ${h.coder.impl || '?'}${h.coder.hardware === true ? ' (GPU)' : h.coder.hardware === false ? ' (CPU)' : ''} · members ${h.members.join('/')}`,
        `verdict: ${s.verdict}`,
        `capture fps p50 ${p50('cap.fps')} · encoder out kbit/s p50 ${p50('enc.outKbps')} · rtt p50 ${p50('net.rttMs')} ms`,
        `queue max p95 ${m['mux.queueMax'] ? m['mux.queueMax'].p95 : '—'} · dropped out ${tot['mux.dropOut'] ?? '—'} · dropped in ${tot['port.dropIn'] ?? '—'} · lost after repair ${tot['rx.lostFinal'] ?? '—'}`,
        `freezes ${tot['bridge.disp.freezes'] ?? '—'} · decoder drops ${tot['bridge.dec.framesDropped'] ?? '—'} · keyframes asked ${tot['bridge.pli'] ?? '—'}`,
    ];
    return out.join('\n');
}
