import { test } from 'node:test';
import assert from 'node:assert/strict';
import { COLUMNS, coreEvents, rowOf, toObjects } from '../src/lib/services/streamlog2.js';
import { rates } from '../src/lib/services/streamrates.js';

// STREAM-METRICS-1b (the core's clarified fields): the regulator's step is 0–4, the rate's cap and the
// encoder's output are separate columns, the pacer comes from the desktop's capture, and the core's
// "Stream event" lines become events. The call's ID never reaches the file.

test('the core\'s stream events are read into events, with the call ID left out', () => {
  const T0 = Date.parse('2026-12-01T10:00:00.000Z');
  const entries = [
    { time: new Date(T0 + 3000).toISOString(), level: 'info', message: 'Stream event', attrs: { event: 'regulator', step: 2, reason: 'queue', target: 1800, call_id: 'call_secret' } },
    { time: new Date(T0 + 5000).toISOString(), level: 'info', message: 'Stream event', attrs: { event: 'path', to: 'relay', ip: '198.51.100.9' } },
    { time: new Date(T0 + 6000).toISOString(), level: 'info', message: 'something else', attrs: { event: 'keyframe' } },
  ];
  const ev = coreEvents(entries, T0);
  assert.equal(ev.length, 2, 'only the Stream event lines');
  assert.deepEqual(ev[0], { t: 3, kind: 'regulator', step: '2', reason: 'queue', target: '1800' });
  assert.equal(ev[1].kind, 'path');
  const text = JSON.stringify(ev);
  assert.doesNotMatch(text, /call_secret/, 'no call ID');
  assert.doesNotMatch(text, /198\.51\.100\.9/, 'no address');
});

test('the new columns are there, by their stage names', () => {
  for (const c of ['enc.outKbps', 'rate.cap', 'enc.appLimited', 'pace.queueMs', 'mux.dropFull', 'mux.dropAged', 'port.queue', 'port.queueMax',
    'path.id', 'path.carrier', 'rx.kbps', 'rx.reordered', 'rx.assembleP95Ms', 'fb.kbps', 'fb.step', 'tx.packetsOut', 'aud.dropped', 'bridge.restarts', 'sys.cpuPct', 'sys.memMB']) {
    assert.ok(COLUMNS.includes(c), c);
  }
  assert.ok(!COLUMNS.includes('sys.cpu'), 'the old empty cpu column is replaced');
});

test('the encoder\'s output is the core\'s encOutKbps; the cap is the regulator\'s ceiling', () => {
  const a = { at: 0, browser: { bytes: 0 }, node: {} };
  const b = { at: 1000, browser: { bytes: 0 }, node: { encOutKbps: 2400, sendKbps: 3000, step: 1 } };
  const r = rates(a, b, true);
  const o = toObjects(COLUMNS, [rowOf(r)])[0];
  assert.equal(o['enc.outKbps'], 2400);
  assert.equal(o['rate.cap'], 3000);
  assert.equal(o['rate.step'], 1);
});

test('the pacer\'s queue comes from the desktop capture when it is there', () => {
  const a = { at: 0, browser: {}, node: {}, pacerMs: 0 };
  const b = { at: 1000, browser: {}, node: { paceQueueMs: 99 }, pacerMs: 12.5 };
  assert.equal(rates(a, b, true).paceQueueMs, 12.5, 'the capture\'s figure first');
  const c = { at: 1000, browser: {}, node: { paceQueueMs: 99 } };
  assert.equal(rates(a, c, true).paceQueueMs, 99, 'the core\'s figure when the capture is not running');
});

test('the mux drops by reason and the receiver\'s counters are made per second', () => {
  const a = { at: 0, browser: {}, node: { muxDropFull: 0, rxPackets: 100 } };
  const b = { at: 1000, browser: {}, node: { muxDropFull: 7, rxPackets: 400 } };
  const o = toObjects(COLUMNS, [rowOf(rates(a, b, false))])[0];
  assert.equal(o['mux.dropFull'], 7);
  assert.equal(o['rx.packets'], 300);
});
