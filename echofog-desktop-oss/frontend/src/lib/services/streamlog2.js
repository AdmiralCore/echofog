// The stream log, format echofog-stream-log/2 (STREAM-METRICS-1b): pure functions, no store and no app
// calls, so the same code writes the log in the window, reads it back and merges two logs in a tool.
//
// Columns are named "stage.metric". A metric the snapshot does not carry is an empty cell (null), never 0.
// Browser counters (getStats) describe the local bridge core<->window in v2 and are named bridge.*; the
// network columns come from the core (CallStreamStats) only.

export const FORMAT = 'echofog-stream-log/2';
export const FORMAT1 = 'echofog-stream-log/1';

/** The columns of /1: the old list, read back as it was written. */
export const OLD_COLUMNS = [
    't', 'fps', 'captureFps', 'encodedFps', 'receivedFps', 'droppedFps', 'width', 'height', 'mbps', 'codecMs', 'bufferMs',
    'packets', 'lostPkts', 'gaps', 'nacked', 'fec', 'retransmitted', 'netIn', 'netOut', 'qDropped', 'qFailed',
    'sendKbps', 'freezes', 'freezeSec', 'pli', 'nack', 'keyframes', 'limit',
];

const num = (v) => (typeof v === 'number' && Number.isFinite(v) ? v : null);
const txt = (v) => (typeof v === 'string' && v !== '' ? v : null);
const bool = (v) => (v === true || v === 1 ? 1 : v === false || v === 0 ? 0 : null);
const round = (v, d = 1) => (num(v) == null ? null : Math.round(v * 10 ** d) / 10 ** d);

// one column: a name and the reading of a per-second row r (the rates() result, see streamrates.js)
const C = (name, get) => ({ name, get });

/** Every column of stream-log/2, in order. */
export const COLS = [
    // capture (the app's own capture, sender)
    C('cap.fps', (r) => round(r.captureFps)),
    C('cap.repeatFps', (r) => round(r.repeatFps)),
    C('cap.supersededFps', (r) => round(r.supersededFps)),
    C('cap.encodeAvgMs', (r) => round(r.encodeAvgMs)),
    C('cap.encodeMaxMs', (r) => round(r.encodeMaxMs)),
    C('cap.loopBusyPct', (r) => round(r.loopBusyPct)),
    // the encoder's latency of the second: submitted to ready (95th percentile, largest), to taken, the deepest queue
    C('cap.encReadyP95Ms', (r) => round(r.encReadyP95Ms)),
    C('cap.encReadyMaxMs', (r) => round(r.encReadyMaxMs)),
    C('cap.encTakenMaxMs', (r) => round(r.encTakenMaxMs)),
    C('cap.encDepthMax', (r) => num(r.encDepthMax)),
    // the graphics card, next to the frames: performance state (0 highest, 8 idle), clocks, encoder busy
    C('gpu.pstate', (r) => num(r.gpuPState)),
    C('gpu.clockMHz', (r) => num(r.gpuClockMHz)),
    C('gpu.memMHz', (r) => num(r.gpuMemMHz)),
    C('gpu.videoMHz', (r) => num(r.gpuVideoMHz)),
    C('gpu.encPct', (r) => num(r.gpuEncPct)),
    // encoder: the bridge's counters, and the core's output and target
    C('bridge.enc.fps', (r) => round(r.encodedFps)),
    C('bridge.enc.codecMs', (r) => round(r.codecMs)),
    C('bridge.enc.kbps', (r) => round(r.mbps * 1000, 0)),
    // what the encoder puts out (the core), against the target and the regulator's ceiling
    C('enc.outKbps', (r) => round(r.encOutKbps, 0)),
    C('enc.qp', (r) => round(r.encQp)), // the encoder's quantiser, second mean and largest (empty until the encoder reports it)
    C('enc.qpMax', (r) => round(r.encQpMax)),
    C('enc.targetKbps', (r) => round(r.targetKbps, 0)),
    C('enc.appLimited', (r) => bool(r.appLimited)),
    C('enc.keyframesServed', (r) => num(r.keyframesServed)), // requests of viewers the core served (a total)
    C('enc.keyframes', (r) => num(r.encKeyframes)), // IDR frames the encoder made this second
    C('enc.keyKB', (r) => num(r.encKeyKB)), // their size this second
    C('enc.askViewer', (r) => num(r.askViewer)), // key pictures the core asked of the encoder this second, by reason
    C('enc.askRewind', (r) => num(r.askRewind)),
    C('enc.askUser', (r) => num(r.askUser)),
    C('enc.dropped', (r) => num(r.qDropped)),
    C('enc.failed', (r) => num(r.qFailed)),
    // pacer and FEC
    C('pace.queueMs', (r) => round(r.paceQueueMs, 0)),
    C('pace.maxBurst', (r) => num(r.maxBurst)),
    C('fec.pct', (r) => round(r.fecPct)),
    // regulator (rate.go)
    C('rate.targetKbps', (r) => round(r.targetKbps, 0)),
    C('rate.cap', (r) => round(r.sendKbps, 0)),
    C('rate.carriedKbps', (r) => round(r.carriedKbps, 0)),
    // 0 clean, 1 hold, 2 mild, 3 heavy, 4 flood (the core's step)
    C('rate.step', (r) => num(r.step)),
    C('rate.state', (r) => txt(r.state)),
    C('rate.reason', (r) => txt(r.cutReason)),
    C('rate.viewers', (r) => num(r.viewers)),
    // the path to the other side: the kind, and the core's numbers
    C('net.path', (r) => txt(r.path)),
    C('net.rttMs', (r) => round(r.rttMs)),
    C('net.cwndKbps', (r) => round(r.cwndKbps, 0)),
    C('net.inflight', (r) => num(r.inflight)),
    C('net.quicLost', (r) => num(r.quicLost)),
    C('net.rttMinMs', (r) => round(r.rttMinMs)),
    C('path.id', (r) => num(r.pathId)),
    C('path.carrier', (r) => txt(r.carrier)),
    // queues and drops of the core's transport, by reason (the sums are mux.dropOut / mux.dropIn)
    C('mux.queue', (r) => num(r.muxQueue)),
    C('mux.queueMax', (r) => num(r.muxQueueMax)),
    C('mux.dropOut', (r) => num(r.netOut)),
    C('mux.dropIn', (r) => num(r.netIn)),
    C('mux.dropFull', (r) => num(r.muxDropFull)),
    C('mux.dropAged', (r) => num(r.muxDropAged)),
    C('mux.sessionDropIn', (r) => num(r.sessionDroppedIn)),
    C('mux.rateDropIn', (r) => num(r.rateDroppedIn)),
    C('port.dropIn', (r) => num(r.portDropIn)),
    C('port.queue', (r) => num(r.portQueue)),
    C('port.queueMax', (r) => num(r.portQueueMax)),
    // reception and repair (the viewer), from the core
    C('rx.kbps', (r) => round(r.rxKbps, 0)),
    C('rx.packets', (r) => num(r.rxPackets)),
    C('rx.reordered', (r) => num(r.rxReordered)),
    C('rx.dup', (r) => num(r.rxDup)),
    C('rx.jitterMs', (r) => round(r.rxJitterMs)),
    C('rx.assembleP50Ms', (r) => round(r.assembleMsP50)),
    C('rx.assembleP95Ms', (r) => round(r.assembleMsP95)),
    C('rx.incomplete', (r) => num(r.incomplete)),
    C('rx.lateAfterGiveUp', (r) => num(r.lateAfterGiveUp)),
    C('rx.keyframeRequests', (r) => num(r.keyframeRequests)),
    C('rx.nackRepaired', (r) => num(r.nackRepaired)),
    C('rx.gaps', (r) => num(r.gaps)),
    C('rx.lostFinal', (r) => num(r.lostFinal)),
    C('rx.nacked', (r) => num(r.nacked)),
    C('rx.fecRepaired', (r) => num(r.fec)),
    C('rx.retransmitted', (r) => num(r.retransmitted)),
    C('rx.still', (r) => bool(r.still)),
    // the local bridge: decoder, display, jitter buffer (browser getStats)
    C('dec.fps', (r) => round(r.decFps)), // frames decoded
    C('dec.ms', (r) => round(r.decMs)), // mean processingDuration of the shown frames
    // PIC-PACE-1: what the window shows, by requestVideoFrameCallback (empty: no callback, a hidden window, a still second)
    C('show.fps', (r) => round(r.shownFps)),
    C('show.p50', (r) => round(r.showP50)),
    C('show.p95', (r) => round(r.showP95)),
    C('show.p99', (r) => round(r.showP99)),
    C('show.maxMs', (r) => round(r.showMaxMs)),
    C('show.longPct', (r) => round(r.showLongPct)),
    C('show.stutters', (r) => num(r.showStutters)),
    C('show.paceErrP95', (r) => round(r.showPaceErrP95)),
    C('show.hz', (r) => round(r.showHz, 0)),
    C('bridge.dec.codecMs', (r) => round(r.codecMs)),
    C('bridge.dec.framesDropped', (r) => num(r.droppedFps)),
    C('bridge.jb.ms', (r) => round(r.bufferMs, 0)),
    C('bridge.disp.intervalMs', (r) => round(r.dispIntervalMs)),
    C('bridge.disp.jitterMs', (r) => round(r.dispJitterMs)),
    C('bridge.disp.freezes', (r) => num(r.freezeEvents)),
    C('bridge.disp.freezeSec', (r) => round(r.freezeSec)),
    C('bridge.lost', (r) => num(r.lostPkts)),
    C('bridge.pli', (r) => num(r.pliDelta)),
    C('bridge.nack', (r) => num(r.nack)),
    C('bridge.kbps', (r) => round(r.mbps * 1000, 0)),
    // the sound: the bridge's audio counters
    C('bridge.aud.outKbps', (r) => round(r.audOutKbps, 0)),
    C('bridge.aud.inKbps', (r) => round(r.audInKbps, 0)),
    C('bridge.aud.concealPct', (r) => round(r.audConcealPct)),
    C('bridge.aud.jbMs', (r) => round(r.audJbMs, 0)),
    C('bridge.aud.insDecel', (r) => num(r.audInsDecel)),
    C('bridge.aud.remAccel', (r) => num(r.audRemAccel)),
    C('bridge.aud.level', (r) => round(r.audLevel, 3)),
    // the system and the window (sender and viewer alike)
    C('sys.visible', (r) => bool(r.sysVisible)),
    C('sys.focus', (r) => bool(r.sysFocus)),
    C('sys.cpuPct', (r) => round(r.cpuPct)),
    C('sys.memMB', (r) => round(r.memMB, 0)),
    C('sys.netType', (r) => txt(r.sysNet)),
    // the path's feedback to the sender, the sender's own sound, the bridge's counters (the core)
    C('fb.kbps', (r) => round(r.fbKbps, 0)),
    C('fb.loss', (r) => round(r.fbLoss)),
    C('fb.delayMs', (r) => round(r.fbDelayMs)),
    C('fb.step', (r) => num(r.fbStep)),
    C('fec.packets', (r) => num(r.fecPackets)),
    C('tx.packetsOut', (r) => num(r.packetsOut)),
    C('aud.sent', (r) => num(r.audSent)),
    C('aud.delivered', (r) => num(r.audDelivered)),
    C('aud.dropped', (r) => num(r.audDropped)),
    C('bridge.rtp', (r) => num(r.bridgeRtp)),
    C('bridge.dropped', (r) => num(r.bridgeDropped)),
    C('bridge.restarts', (r) => num(r.bridgeRestarts)),
];

/** The column names of stream-log/2, in the order of the samples. */
export const COLUMNS = COLS.map((c) => c.name);

/** One second as a list of values in COLUMNS order; an absent reading is null. */
export function rowOf(r) {
    return COLS.map((c) => {
        const v = c.get(r || {});
        return v === undefined ? null : v;
    });
}

/** Rows (lists) to objects keyed by column name. */
export function toObjects(columns, rows) {
    return rows.map((row) => Object.fromEntries(columns.map((c, i) => [c, row[i] ?? null])));
}

// --- reading ---------------------------------------------------------------------------------

/**
 * parseLog(text): a log of format /1 or /2 as { format, head, columns, rows (objects), events, log }.
 * /1 keeps its own column names and has no events.
 */
export function parseLog(text) {
    const obj = JSON.parse(text);
    const format = obj.format;
    if (format !== FORMAT && format !== FORMAT1) throw new Error('unknown stream log format: ' + format);
    const columns = format === FORMAT1 ? OLD_COLUMNS : obj.columns;
    const { columns: _c, samples = [], events = [], log = [], ...head } = obj;
    return { format, head, columns, rows: toObjects(columns, samples), events, log };
}

// --- verdict and summary ---------------------------------------------------------------------

const vals = (rows, k) => rows.map((o) => o[k]).filter((v) => typeof v === 'number' && Number.isFinite(v));
const share = (rows, f) => (rows.length ? rows.filter(f).length / rows.length : 0);
const sumOf = (rows, k) => vals(rows, k).reduce((a, b) => a + b, 0);
function pct(list, p) {
    if (!list.length) return null;
    const s = list.slice().sort((a, b) => a - b);
    return s[Math.min(s.length - 1, Math.floor((p / 100) * s.length))];
}
const median = (rows, k) => pct(vals(rows, k), 50);

/** The bottleneck names, in the order the verdict checks them. */
export const VERDICTS = ['capture', 'encoder', 'app-limited', 'regulator', 'net-out', 'relay', 'net-in', 'repair', 'decoder', 'render', 'audio', 'none'];

/**
 * verdict(rows, { own, nominalFps }): the one bottleneck of the stream, by the rules below (the first that
 * holds wins). The rules read the columns; a column that is empty does not count.
 *   capture     sender: the app captures under 60% of the nominal frame rate for most seconds
 *   encoder     sender: the encoder takes longer per frame than a frame lasts (median)
 *   app-limited sender: the output stays under 70% of the target with an empty queue (a still screen);
 *               viewer: the picture was still most of the time
 *   regulator   sender: the regulator cut the target for a third of the seconds, and the path lost nothing
 *   net-out     sender: the mux dropped datagrams in more than 10% of the seconds (relay when the path is one)
 *   net-in      viewer: the media port or the mux dropped datagrams in more than 10% of the seconds (relay when so)
 *   repair      viewer: frames still lost after repair in more than 10% of the seconds, with repairs running
 *   decoder     viewer: the local decoder takes longer per frame than a frame lasts, or drops frames
 *   render      viewer: display intervals jitter beyond twice a frame (95th percentile), or more than a tenth of the
 *               seconds have over 5% of the show intervals longer than 1.5 frames (show.longPct)
 *   audio       the sound: concealed samples above 2% at the 95th percentile
 */
export function verdict(rows, { own = false, nominalFps = 30 } = {}) {
    const frame = 1000 / (nominalFps || 30);
    const path = (rows.find((o) => o['net.path']) || {})['net.path'];
    const relay = path === 'relay';
    if (own) {
        if (share(rows, (o) => o['cap.fps'] != null && o['cap.fps'] < 0.6 * nominalFps) > 0.5) return 'capture';
        const cm = median(rows, 'bridge.enc.codecMs');
        if (cm != null && cm > frame) return 'encoder';
        if (share(rows, (o) => o['enc.appLimited'] === 1) > 0.5) return 'app-limited';
        if (share(rows, (o) => !!o['rate.reason']) > 1 / 3 && sumOf(rows, 'mux.dropOut') === 0 && sumOf(rows, 'enc.dropped') === 0) return 'regulator';
        if (share(rows, (o) => (o['mux.dropOut'] || 0) > 0) > 0.1) return relay ? 'relay' : 'net-out';
    } else {
        if (share(rows, (o) => o['rx.still'] === 1) > 0.5) return 'app-limited';
        if (share(rows, (o) => (o['port.dropIn'] || 0) > 0) > 0.1) return relay ? 'relay' : 'net-in';
        if (share(rows, (o) => (o['mux.dropIn'] || 0) > 0) > 0.1) return relay ? 'relay' : 'net-in';
        if (share(rows, (o) => (o['rx.lostFinal'] || 0) > 0) > 0.1) {
            return sumOf(rows, 'rx.nacked') + sumOf(rows, 'rx.fecRepaired') > 0 ? 'repair' : 'net-in';
        }
        const dm = median(rows, 'bridge.dec.codecMs');
        if ((dm != null && dm > frame) || share(rows, (o) => (o['bridge.dec.framesDropped'] || 0) > 0) > 0.1) return 'decoder';
        const jp = pct(vals(rows, 'bridge.disp.jitterMs'), 95);
        if (jp != null && jp > 2 * frame) return 'render';
        // PIC-PACE-1: more than a tenth of the seconds with over 5 % of the intervals longer than 1.5 frames
        if (share(rows, (o) => (o['show.longPct'] ?? 0) > 5) > 0.1) return 'render';
    }
    const cp = pct(vals(rows, 'bridge.aud.concealPct'), 95);
    if (cp != null && cp > 2) return 'audio';
    return 'none';
}

/** summarize(rows, { own, nominalFps }): the p50, p95 and max of the key columns, the totals of the
 *  counters, and the verdict. Empty columns are left out, not counted as 0. */
export function summarize(rows, { own = false, nominalFps = 30 } = {}) {
    const keys = ['cap.fps', 'bridge.enc.fps', 'enc.outKbps', 'enc.targetKbps', 'bridge.enc.codecMs', 'pace.queueMs', 'mux.queueMax',
        'net.rttMs', 'rx.lostFinal', 'rx.gaps', 'dec.fps', 'show.fps', 'show.p95', 'show.longPct', 'show.paceErrP95', 'bridge.dec.codecMs', 'bridge.disp.jitterMs', 'bridge.jb.ms',
        'bridge.aud.concealPct', 'bridge.kbps'];
    const metrics = {};
    for (const k of keys) {
        const v = vals(rows, k);
        if (v.length) metrics[k] = { p50: pct(v, 50), p95: pct(v, 95), max: Math.max(...v) };
    }
    const totals = {};
    for (const k of ['mux.dropOut', 'mux.dropIn', 'port.dropIn', 'enc.dropped', 'enc.failed', 'rx.gaps', 'rx.lostFinal', 'rx.nacked',
        'rx.fecRepaired', 'rx.retransmitted', 'bridge.dec.framesDropped', 'bridge.disp.freezes', 'bridge.lost', 'bridge.pli']) {
        if (vals(rows, k).length) totals[k] = sumOf(rows, k);
    }
    return { seconds: rows.length, metrics, totals, verdict: verdict(rows, { own, nominalFps }) };
}

// --- writing ---------------------------------------------------------------------------------

/** The anonymizer of a log: peer IDs become p1, p2…, IPv4 addresses become "ip". */
export function anonymizer() {
    const names = new Map();
    const alias = (id) => {
        if (!names.has(id)) names.set(id, 'p' + (names.size + 1));
        return names.get(id);
    };
    return (s) => String(s)
        .replace(/\b\d{1,3}(?:\.\d{1,3}){3}\b/g, 'ip')
        .replace(/\b[0-9a-f]{12,64}\b/gi, alias);
}

/** One line of the app's log, with the attributes except the call's ID. */
export function logLine(e, anon) {
    const attrs = Object.entries(e.attrs || {})
        .filter(([k]) => k !== 'call_id' && k !== 'callId')
        .map(([k, v]) => `${k}=${anon(v)}`)
        .join(' ');
    const at = new Date(e.time);
    const time = isNaN(at) ? '' : at.toISOString().slice(11, 23);
    return `${time} ${String(e.level || '').toUpperCase()} ${anon(e.message)}${attrs ? ' ' + attrs : ''}`;
}

/** renderLog({ head, rows, events, log }): the file, one second per line so it reads in a text editor. */
export function renderLog({ head, rows, events = [], log = [] }) {
    let text = '{\n';
    for (const [k, v] of Object.entries(head)) text += `${JSON.stringify(k)}: ${JSON.stringify(v)},\n`;
    text += `"columns": ${JSON.stringify(COLUMNS)},\n`;
    text += `"samples": [\n${rows.map((r) => JSON.stringify(r)).join(',\n')}\n],\n`;
    text += `"events": [\n${events.map((e) => JSON.stringify(e)).join(',\n')}\n],\n`;
    text += `"log": [\n${log.map((l) => JSON.stringify(l)).join(',\n')}\n]\n}\n`;
    return text;
}

/**
 * coreEvents(entries, startedAt, anon): the core's "Stream event" lines of the app's log as events. The core
 * writes event=regulator|path|keyframe|overflow|network-changed|bridge-restart|viewer and its attributes; the
 * call's ID is left out and the rest goes through the anonymizer.
 */
export function coreEvents(entries, startedAt, anon = anonymizer()) {
  const out = [];
  for (const e of entries || []) {
    if (e.message !== 'Stream event') continue;
    const at = Date.parse(e.time);
    if (!(at >= startedAt - 5000)) continue;
    const { event, component, call_id, callId, ...rest } = e.attrs || {};
    const kind = String(event || 'core');
    const attrs = Object.fromEntries(Object.entries(rest).map(([k, v]) => [k, anon(v)]));
    out.push({ t: Math.round((at - startedAt) / 1000), kind, ...attrs });
  }
  return out;
}

// --- merging two logs (the sender's and the viewer's) ----------------------------------------

/**
 * mergeLogs(a, b): one series on the sender's seconds. b is the viewer's log. Each side writes its clock
 * correction (head.clockCorrMs); the viewer's clock is moved onto the sender's by
 * a.clockCorrMs − b.clockCorrMs before the seconds are matched. Columns are prefixed s. (sender) and v.
 * (viewer); a second one side lacks is empty on that side.
 */
export function mergeLogs(a, b) {
    const aStart = Date.parse(a.head.started);
    const off = (num(a.head.clockCorrMs) || 0) - (num(b.head.clockCorrMs) || 0);
    const bStart = Date.parse(b.head.started) + off;
    const cols = ['t', ...a.columns.map((c) => 's.' + c), ...b.columns.map((c) => 'v.' + c)];
    const first = Math.min(0, Math.floor((bStart - aStart) / 1000));
    const last = Math.max(a.rows.length, Math.ceil((bStart - aStart) / 1000) + b.rows.length);
    const rows = [];
    for (let t = first; t < last; t++) {
        const ra = t >= 0 && t < a.rows.length ? a.rows[t] : null;
        const j = Math.round((aStart + t * 1000 - bStart) / 1000);
        const rb = j >= 0 && j < b.rows.length ? b.rows[j] : null;
        if (!ra && !rb) continue;
        rows.push([t, ...a.columns.map((c) => (ra ? ra[c] ?? null : null)), ...b.columns.map((c) => (rb ? rb[c] ?? null : null))]);
    }
    return { format: FORMAT, columns: cols, rows };
}
