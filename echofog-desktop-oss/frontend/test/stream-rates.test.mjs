import { test } from 'node:test';
import assert from 'node:assert/strict';
import { rates } from '../src/lib/services/streamrates.js';
import { rowOf, toObjects, COLUMNS, verdict } from '../src/lib/services/streamlog2.js';

// STREAM-METRICS-1b: the per-second rates from two snapshots. A counter the snapshot does not carry is
// null (an empty log cell), never 0; the sound and the display come from the bridge's counters.

const snap = (at, browser, node, audio) => ({ at, browser, node, audio: audio || {} });

test('a counter the core does not send is null, not 0', () => {
  const a = snap(0, { bytes: 0, encoded: 0 }, {});
  const b = snap(1000, { bytes: 1000, encoded: 30 }, {});
  const r = rates(a, b, true);
  assert.equal(r.gaps, null, 'no core loss counter: empty');
  assert.equal(r.targetKbps, null, 'no regulator target: empty');
  assert.equal(r.encodedFps, 30, 'the bridge did count');
});

test('a counter the core does send is a per-second number, 0 included', () => {
  const a = snap(0, { bytes: 0 }, { lost: 10, targetKbps: 2000 });
  const b = snap(2000, { bytes: 0 }, { lost: 10, targetKbps: 1500 });
  const r = rates(a, b, true);
  assert.equal(r.gaps, 0, 'counted, and nothing new');
  assert.equal(r.targetKbps, 1500);
});

test('the sender with a quiet encoder and an empty queue is app-limited', () => {
  const a = snap(0, { bytes: 0, captured: 0, encoded: 0 }, { sendKbps: 0, targetKbps: 4000, muxQueue: 0 });
  const b = snap(1000, { bytes: 0, captured: 30, encoded: 30 }, { sendKbps: 300, encOutKbps: 300, targetKbps: 4000, appLimited: true });
  assert.equal(rates(a, b, true).appLimited, 1, 'the core says it');
  assert.equal(rates(a, snap(1000, { bytes: 0 }, { targetKbps: 4000 }), true).appLimited, null, 'no core figure: empty');
});

test('the display interval and its jitter come from the inter-frame sums', () => {
  const a = snap(0, { decoded: 0, interTotal: 0, interSq: 0 }, {});
  // 30 frames, each 0.04 s apart: the sum of intervals is 1.2 s, of squares 0.048 s^2
  const b = snap(1000, { decoded: 30, interTotal: 1.2, interSq: 0.048 }, {});
  const r = rates(a, b, false);
  assert.ok(Math.abs(r.dispIntervalMs - 40) < 0.01, 'mean interval 40 ms');
  assert.ok(r.dispJitterMs < 0.01, 'no jitter');
});

test('the sound: concealed samples in percent and the bridge\'s sent and received kbit/s', () => {
  const a = snap(0, {}, {}, { sentBytes: 0, recvBytes: 0, concealed: 0, totalSamples: 0 });
  const b = snap(1000, {}, {}, { sentBytes: 4000, recvBytes: 2000, concealed: 50, totalSamples: 1000 });
  const r = rates(a, b, false);
  assert.equal(r.audConcealPct, 5);
  assert.equal(r.audOutKbps, 32, '4000 bytes a second');
  assert.equal(r.audInKbps, 16);
});

test('a row of the log names its columns and holds nulls for what is missing', () => {
  const o = toObjects(COLUMNS, [rowOf({ captureFps: 30 })])[0];
  assert.equal(o['cap.fps'], 30);
  assert.equal(o['rx.lostFinal'], null);
  assert.equal(o['sys.netType'], null);
});

test('a still picture the viewer watches reads app-limited through the rates too', () => {
  const a = snap(0, { packets: 0, decoded: 0 }, { packets: 0 });
  const b = snap(1000, { packets: 5, decoded: 1 }, { delivered: 5 });
  const r = rates(a, b, false);
  assert.equal(r.still, 1);
  assert.equal(verdict([toObjects(COLUMNS, [rowOf(r)])[0]], { own: false, nominalFps: 30 }), 'app-limited');
});
