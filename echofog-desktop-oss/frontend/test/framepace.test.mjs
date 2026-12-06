import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createPaceMeter, paceStats, observeVideo, medianHz } from '../src/lib/framepace.js';
import { shownFrames } from '../src/lib/bridgewatch.js';
import { rates } from '../src/lib/services/streamrates.js';
import { COLUMNS, rowOf, toObjects, verdict } from '../src/lib/services/streamlog2.js';
import call from '../src/lib/i18n/ns/call.js';

// PIC-PACE-1: the intervals between the frames the window shows, from requestVideoFrameCallback.

// feeds a meter the callbacks of a video: gaps[i] is the time between shows (ms), cap[i] the capture time between
// the frame and the one before it (ms); presentedStep is how many frames the compositor took per callback
function feed(meter, gaps, cap, { presentedStep = () => 1, t0 = 1000, rtp0 = 90000 } = {}) {
  let t = t0, rtp = rtp0, presented = 0;
  meter.onFrame(t, { presentationTime: t, presentedFrames: ++presented, rtpTimestamp: rtp, processingDuration: 0.002 });
  for (let i = 0; i < gaps.length; i++) {
    t += gaps[i];
    rtp = (rtp + Math.round(cap[i] * 90)) >>> 0;
    presented += presentedStep(i);
    meter.onFrame(t, { presentationTime: t, presentedFrames: presented, rtpTimestamp: rtp, processingDuration: 0.002 });
  }
}
const same = (n, v) => Array.from({ length: n }, () => v);
const opts = { fps: 60, hz: 60 };

test('an even 60 fps: p95 about 16.7 ms, no long intervals, no pace error', () => {
  const m = createPaceMeter();
  const a = m.snapshot();
  feed(m, same(600, 1000 / 60), same(600, 1000 / 60));
  const s = paceStats(a, m.snapshot(), opts);
  assert.ok(s, 'there are stats');
  assert.ok(Math.abs(s.p95 - 16.7) <= 1, 'p95 ' + s.p95);
  assert.ok(Math.abs(s.p50 - 16.7) <= 1, 'p50 ' + s.p50);
  assert.equal(s.longPct, 0);
  assert.equal(s.stutters, 0);
  assert.ok(s.paceErrP95 <= 1, 'pace error ' + s.paceErrP95);
  assert.ok(s.frames > 0);
});

test('144 fps on a 60 Hz screen: the 2-3 frame alternation shows as pace error, not as long intervals', () => {
  const m = createPaceMeter();
  const a = m.snapshot();
  // the screen takes a frame every 16.67 ms; the source made 2 or 3 frames (13.9 or 20.8 ms) in between
  const cap = Array.from({ length: 600 }, (_, i) => (i % 2 ? 3 : 2) * (1000 / 144));
  feed(m, same(600, 1000 / 60), cap);
  const s = paceStats(a, m.snapshot(), { fps: 144, hz: 60 });
  assert.equal(s.longPct, 0, "the period is the screen's, not the stream's");
  assert.ok(s.paceErrP95 >= 3 && s.paceErrP95 <= 5, 'the alternation is caught: ' + s.paceErrP95);
});

test('one hole of 100 ms is one stutter', () => {
  const m = createPaceMeter();
  const a = m.snapshot();
  const gaps = same(300, 1000 / 60);
  gaps[150] = 100;
  const cap = same(300, 1000 / 60);
  cap[150] = 100;
  feed(m, gaps, cap);
  const s = paceStats(a, m.snapshot(), opts);
  assert.equal(s.stutters, 1);
  assert.ok(s.maxMs >= 99 && s.maxMs <= 101, 'max ' + s.maxMs);
  assert.ok(s.longPct > 0 && s.longPct < 1, 'long ' + s.longPct);
});

test('a steady variable rate is no pace error, a shift of frames on the way is', () => {
  const m = createPaceMeter();
  const a = m.snapshot();
  feed(m, same(300, 20), same(300, 20)); // a game at 50 fps: capture and show both take 20 ms
  assert.ok(paceStats(a, m.snapshot(), opts).paceErrP95 <= 1, 'a steady 50 fps is even');
  const b = m.snapshot();
  const shown = same(300, 20).map((v, i) => (i % 2 ? v + 10 : v - 10)); // the frames come late and early
  feed(m, shown, same(300, 20), { t0: 100000, rtp0: 5000000 });
  assert.ok(paceStats(b, m.snapshot(), opts).paceErrP95 >= 9, 'frames moved on the way: pace error');
});

test('frames the callback missed count in the shown frames, each with its share of the gap', () => {
  const m = createPaceMeter();
  const a = m.snapshot();
  feed(m, same(60, 1000 / 30), same(60, 1000 / 30), { presentedStep: () => 2 });
  const s = paceStats(a, m.snapshot(), { fps: 60, hz: 60 });
  assert.equal(s.frames, 121, 'presentedFrames went up by two a callback, 60 times, from 1');
  assert.ok(Math.abs(s.p50 - 16.7) <= 1);
});

test('the meter does a bounded amount of work per callback: fixed memory, one count per frame, nothing kept', () => {
  // the cost is judged by what the meter keeps, not by the clock: a busy machine cannot decide it
  const m = createPaceMeter();
  const meta = { presentationTime: 0, presentedFrames: 0, rtpTimestamp: 0, processingDuration: 0.001 };
  const feed = (from, to) => {
    for (let i = from; i <= to; i++) {
      meta.presentationTime = i * 16.7; meta.presentedFrames = i; meta.rtpTimestamp = (i * 1503) >>> 0;
      m.onFrame(meta.presentationTime, meta);
    }
  };
  feed(1, 2);
  const small = m.snapshot();
  feed(3, 10000);
  const big = m.snapshot();
  assert.equal(big.hist.length, small.hist.length, 'the histogram does not grow');
  assert.equal(big.err.length, small.err.length, 'the error histogram does not grow');
  assert.equal(big.ring.length, small.ring.length, 'the tail ring does not grow');
  assert.equal(big.n, 9999, 'one count for each interval between frames');
  assert.equal(big.hist.reduce((a, b) => a + b, 0), big.n, 'every count is in a bucket');
  assert.equal(big.decN, 10000);
});

test("the median of the screen's refresh intervals gives its frequency", () => {
  assert.ok(Math.abs(medianHz([16.7, 16.6, 16.8, 33, 16.7]) - 60) < 1);
  assert.equal(medianHz([]), null);
});

// the rates: show.* columns, dec.fps for the decoder, empty cells for a still or hidden window
function viewerRates({ hidden = false, still = false } = {}) {
  const m = createPaceMeter();
  const a = { at: 0, browser: { decoded: 0, packets: 0 }, node: {}, audio: {}, show: m.snapshot(), hz: 60, nominalFps: 60, hidden };
  feed(m, same(60, 1000 / 60), same(60, 1000 / 60));
  const b = { at: 1000, browser: { decoded: still ? 0 : 55, packets: still ? 5 : 1200 }, node: { lost: 0 }, audio: {}, show: m.snapshot(), hz: 60, nominalFps: 60, hidden };
  return rates(a, b, false);
}

test("the columns of the shown frames sit in the log; the decoder's count is dec.fps", () => {
  const r = viewerRates();
  const o = toObjects(COLUMNS, [rowOf(r)])[0];
  for (const c of ['show.fps', 'show.p50', 'show.p95', 'show.p99', 'show.maxMs', 'show.longPct', 'show.stutters', 'show.paceErrP95', 'show.hz', 'dec.ms', 'dec.fps', 'enc.qp', 'enc.qpMax']) {
    assert.ok(COLUMNS.includes(c), 'column ' + c);
  }
  assert.ok(Math.abs(o['show.p95'] - 16.7) <= 1);
  assert.equal(o['show.longPct'], 0);
  assert.equal(o['show.hz'], 60);
  assert.equal(o['dec.ms'], 2, 'the mean processingDuration, ms');
  assert.equal(o['dec.fps'], 55, 'decoded frames');
  assert.ok(r.shownFps > 0 && r.shownFps !== 55, 'shownFps counts shown frames, not decoded');
  assert.ok(!COLUMNS.includes('bridge.dec.fps'), 'the old name is gone');
});

test('a hidden window and a still screen leave the cells empty', () => {
  for (const r of [viewerRates({ hidden: true }), viewerRates({ still: true })]) {
    const o = toObjects(COLUMNS, [rowOf(r)])[0];
    assert.equal(o['show.p95'], null);
    assert.equal(o['show.longPct'], null);
    assert.equal(o['show.paceErrP95'], null);
  }
});

test('without requestVideoFrameCallback the columns stay empty, with no fallback', () => {
  const r = rates({ at: 0, browser: { decoded: 0 }, node: {}, audio: {} }, { at: 1000, browser: { decoded: 30 }, node: {}, audio: {} }, false);
  const o = toObjects(COLUMNS, [rowOf(r)])[0];
  assert.equal(o['show.fps'], null);
  assert.equal(o['show.p95'], null);
  assert.equal(o['dec.fps'], 30);
});

test("the qp columns are the encoder's figures when it gives them, empty before", () => {
  const a = { at: 0, browser: {}, node: {}, audio: {} };
  const none = toObjects(COLUMNS, [rowOf(rates(a, { at: 1000, browser: {}, node: {}, audio: {} }, true))])[0];
  assert.equal(none['enc.qp'], null);
  const b = { at: 1000, browser: { qpAvg: 27.4, qpMax: 38 }, node: {}, audio: {} };
  const o = toObjects(COLUMNS, [rowOf(rates(a, b, true))])[0];
  assert.equal(o['enc.qp'], 27.4);
  assert.equal(o['enc.qpMax'], 38);
});

test('the verdict says render when many seconds have long intervals', () => {
  const rows = (pctOf) => Array.from({ length: 30 }, (_, i) => ({ t: i, 'dec.fps': 60, 'show.fps': 60, 'show.longPct': pctOf(i) }));
  assert.equal(verdict(rows(() => 12), { own: false, nominalFps: 60 }), 'render');
  assert.notEqual(verdict(rows(() => 0.5), { own: false, nominalFps: 60 }), 'render');
});

// one watcher per video
function fakeVideo() {
  const v = { videoWidth: 1920, regs: 0, cb: null, requestVideoFrameCallback(cb) { v.regs++; v.cb = cb; return v.regs; } };
  v.fire = (now, meta) => { const c = v.cb; v.cb = null; c(now, meta); };
  return v;
}

test('one callback chain serves the bridge watch and the pace meter', () => {
  const v = fakeVideo();
  const doc = { querySelectorAll: () => [v] };
  const e1 = observeVideo(v), e2 = observeVideo(v);
  assert.equal(e1, e2, 'the same watcher');
  assert.equal(v.regs, 1, 'one callback registered');
  assert.equal(shownFrames(doc), 0);
  assert.equal(v.regs, 1, 'the bridge watch added no second chain');
  v.fire(1016.7, { presentationTime: 1016.7, presentedFrames: 1, rtpTimestamp: 1, processingDuration: 0.002 });
  v.fire(1033.4, { presentationTime: 1033.4, presentedFrames: 2, rtpTimestamp: 1504, processingDuration: 0.002 });
  assert.equal(shownFrames(doc), 2, 'the bridge watch counts the same callbacks');
  assert.equal(e1.meter.snapshot().n, 1, 'and the meter got one interval from them');
  assert.equal(v.regs, 3, 'one pending callback at a time');
});

test('a video without the callback has no chain and no stats', () => {
  const v = { videoWidth: 640 };
  const e = observeVideo(v);
  assert.equal(e.supported, false);
  assert.equal(paceStats(e.meter.snapshot(), e.meter.snapshot(), opts), null);
});

test('the tile has a line of evenness in ru and en, and the window feeds the snapshot', () => {
  for (const lang of ['en', 'ru']) assert.ok(call[lang]['call.st.pace'], lang);
  assert.match(call.ru['call.st.pace'], /ровность/i);
  const tile = readFileSync(new URL('../src/lib/components/call/StreamStats.svelte', import.meta.url), 'utf8');
  assert.match(tile, /call\.st\.pace/);
  const svc = readFileSync(new URL('../src/lib/services/call.service.js', import.meta.url), 'utf8');
  assert.match(svc, /observeVideo/);
  assert.match(svc, /qpAvg: n\.qpAvg/);
});
