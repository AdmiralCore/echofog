import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, mkdtempSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { COLUMNS, COLS, FORMAT, FORMAT1, OLD_COLUMNS, rowOf, toObjects, parseLog, verdict, summarize, renderLog, anonymizer, logLine, mergeLogs, VERDICTS } from '../src/lib/services/streamlog2.js';
import call from '../src/lib/i18n/ns/call.js';

// STREAM-METRICS-1b: the stream log in format /2 (named columns, events, a verdict), the reading of /1, the
// merge of the sender's and the viewer's logs, and no address or key in the file.

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const streamlogSrc = read('../src/lib/services/streamlog.js');
const statsSrc = read('../src/lib/components/call/StreamStats.svelte');

// a row (a list in COLUMNS order) from named readings
const row = (vals) => rowOf(vals);
const seconds = (n, f) => Array.from({ length: n }, (_, i) => f(i));
const objs = (rs) => toObjects(COLUMNS, rs.map((r) => rowOf(r)));

test('the format is /2 and the column names are stage.metric', () => {
  assert.equal(FORMAT, 'echofog-stream-log/2');
  assert.equal(FORMAT1, 'echofog-stream-log/1');
  for (const c of COLUMNS) assert.match(c, /^[a-z0-9]+(\.[a-zA-Z0-9]+)+$/, c);
  for (const k of ['cap.fps', 'enc.outKbps', 'enc.targetKbps', 'rate.reason', 'net.path', 'net.rttMs', 'mux.dropOut', 'port.dropIn', 'rx.lostFinal', 'bridge.dec.codecMs', 'bridge.disp.jitterMs', 'bridge.aud.concealPct', 'sys.visible']) {
    assert.ok(COLUMNS.includes(k), k);
  }
});

test('an absent reading is an empty cell, not 0', () => {
  const r = rowOf({});
  assert.ok(r.every((v) => v === null), 'nothing carried, nothing written');
  const z = rowOf({ captureFps: 0 });
  assert.equal(z[COLUMNS.indexOf('cap.fps')], 0, 'a real 0 is written');
});

test('the bridge\'s browser counters are named bridge.*; the network comes from the core', () => {
  for (const c of COLS) {
    if (c.name.startsWith('bridge.')) continue;
    if (/^(net|mux|port|rx|rate|pace|fec|enc\.(outKbps|targetKbps|keyframes|dropped|failed|appLimited))/.test(c.name)) {
      assert.ok(!/^bridge/.test(c.name));
    }
  }
  assert.ok(COLUMNS.includes('bridge.aud.concealPct') && COLUMNS.includes('bridge.disp.jitterMs'));
});

test('the /1 format is read back with its own columns and no events', () => {
  const old = {
    format: FORMAT1, app: 'x', started: '2026-12-01T10:00:00.000Z', ended: 'stopped', stream: {}, members: [2], coder: {}, truncated: false,
    summary: {},
    columns: OLD_COLUMNS,
    samples: [OLD_COLUMNS.map((c) => (c === 't' ? 0 : c === 'fps' ? 29 : c === 'limit' ? '' : 0))],
    log: ['a line'],
  };
  const log = parseLog(JSON.stringify(old, null, 1));
  assert.equal(log.format, FORMAT1);
  assert.equal(log.rows.length, 1);
  assert.equal(log.rows[0].fps, 29);
  assert.deepEqual(log.events, []);
  assert.deepEqual(log.log, ['a line']);
});

test('a /2 file written by renderLog reads back to the same columns', () => {
  const head = { format: FORMAT, app: 'x', started: '2026-12-01T10:00:00.000Z', streamId: 's1', clockCorrMs: 0 };
  const rs = [row({ captureFps: 30 }), row({ captureFps: 29 })];
  const text = renderLog({ head, rows: rs, events: [{ t: 1, kind: 'path', to: 'relay' }], log: ['l1'] });
  const back = parseLog(text);
  assert.equal(back.format, FORMAT);
  assert.deepEqual(back.columns, COLUMNS);
  assert.equal(back.rows[1]['cap.fps'], 29);
  assert.equal(back.events[0].to, 'relay');
  assert.equal(back.head.streamId, 's1');
});

test('app-limited: the sender\'s output stays far under the target with an empty queue', () => {
  const rs = seconds(60, (i) => ({ captureFps: 30, targetKbps: 4000, sendKbps: 300, appLimited: i % 10 < 8 ? 1 : 0, muxQueue: 0 }));
  const o = objs(rs);
  assert.equal(verdict(o, { own: true, nominalFps: 30 }), 'app-limited');
});

test('net-in: the viewer\'s media port drops datagrams on most seconds, the path is direct', () => {
  const rs = seconds(60, (i) => ({ shownFps: 30, portDropIn: i % 2 ? 5 : 0, netIn: i % 2 ? 5 : 0, path: 'direct' }));
  assert.equal(verdict(objs(rs), { own: false, nominalFps: 30 }), 'net-in');
});

test('relay: the same loss on a relay path is the relay\'s', () => {
  const rs = seconds(60, (i) => ({ shownFps: 30, portDropIn: i % 2 ? 5 : 0, path: 'relay' }));
  assert.equal(verdict(objs(rs), { own: false, nominalFps: 30 }), 'relay');
});

test('regulator: the target was cut on a third of the seconds, and the path lost nothing', () => {
  const rs = seconds(60, (i) => ({ captureFps: 30, encodedFps: 30, sendKbps: 2500, targetKbps: 2500, cutReason: i % 2 ? 'queue' : '', muxQueue: 0, appLimited: 0, qDropped: 0 }));
  assert.equal(verdict(objs(rs), { own: true, nominalFps: 30 }), 'regulator');
});

test('decoder: the local decoder takes longer per frame than a frame lasts', () => {
  const rs = seconds(60, () => ({ shownFps: 30, codecMs: 45, lostPkts: 0 }));
  assert.equal(verdict(objs(rs), { own: false, nominalFps: 30 }), 'decoder');
});

test('capture: the app captures well under the nominal rate', () => {
  const rs = seconds(60, () => ({ captureFps: 8, encodedFps: 8, sendKbps: 1000, targetKbps: 1000 }));
  assert.equal(verdict(objs(rs), { own: true, nominalFps: 30 }), 'capture');
});

test('audio: the concealed samples are above 2% at the 95th percentile', () => {
  const rs = seconds(60, () => ({ shownFps: 30, audConcealPct: 6 }));
  assert.equal(verdict(objs(rs), { own: false, nominalFps: 30 }), 'audio');
});

test('a healthy stream has no bottleneck', () => {
  const rs = seconds(60, () => ({ shownFps: 30, codecMs: 4, lostPkts: 0, portDropIn: 0, netIn: 0, path: 'direct', audConcealPct: 0 }));
  assert.equal(verdict(objs(rs), { own: false, nominalFps: 30 }), 'none');
});

test('a still picture the viewer watches is app-limited, not a network fault', () => {
  const rs = seconds(60, () => ({ shownFps: 1, packets: 5, still: true, lostPkts: 0 }));
  const o = objs(rs);
  assert.equal(verdict(o, { own: false, nominalFps: 30 }), 'app-limited');
});

test('the summary has p50, p95 and max of the key columns, and leaves out what is not there', () => {
  const rs = seconds(40, (i) => ({ captureFps: 30, encOutKbps: 1000 + i, targetKbps: 2000 }));
  const s = summarize(objs(rs), { own: true, nominalFps: 30 });
  assert.equal(s.seconds, 40);
  assert.ok(s.metrics['enc.outKbps'].p50 > 1000 && s.metrics['enc.outKbps'].max === 1039);
  assert.ok(s.metrics['enc.outKbps'].p95 >= s.metrics['enc.outKbps'].p50);
  assert.equal(s.metrics['bridge.dec.codecMs'], undefined, 'an empty column has no line');
  assert.ok(VERDICTS.includes(s.verdict));
});

test('the verdict names are all in Russian and English', () => {
  for (const v of VERDICTS) {
    assert.ok(call.en['call.st.verdict.' + v], 'en ' + v);
    assert.ok(call.ru['call.st.verdict.' + v], 'ru ' + v);
  }
});

test('no address and no key in the file: the anonymizer masks them, the call ID is left out', () => {
  const anon = anonymizer();
  const hex = 'ab'.repeat(32);
  const lines = [
    logLine({ time: '2026-12-01T10:00:00.000Z', level: 'info', message: 'peer ' + hex, attrs: { ip: '203.0.113.7', call_id: 'c-42' } }, anon),
    logLine({ time: '2026-12-01T10:00:01.000Z', level: 'warn', message: 'dial 198.51.100.9:443', attrs: { peer: hex } }, anon),
  ];
  const head = { format: FORMAT, started: '2026-12-01T10:00:00.000Z', streamId: 'stream-1' };
  const text = renderLog({ head, rows: [row({ captureFps: 30 })], log: lines });
  assert.doesNotMatch(text, /\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b/, 'no IPv4');
  assert.doesNotMatch(text, /[0-9a-f]{40,}/i, 'no key');
  assert.doesNotMatch(text, /c-42|callId|call_id/, 'no call ID');
  assert.match(text, /p1/, 'peers are p1, p2…');
});

test('the stream log writer keeps the call ID and IPs out of the header', () => {
  assert.doesNotMatch(streamlogSrc, /callId\s*:/, 'the header has no call ID');
  assert.match(streamlogSrc, /format: FORMAT/, 'the header writes /2');
  assert.match(streamlogSrc, /streamId/, 'the header names the stream');
  assert.match(streamlogSrc, /clockCorrMs/, 'the header carries the clock correction'); assert.doesNotMatch(streamlogSrc, /clockOffsetMs/);
});

test('two logs merge into one series on the sender\'s seconds, with the viewer\'s clock moved by the offset', () => {
  const T0 = Date.parse('2026-12-01T10:00:00.000Z');
  const a = parseLog(renderLog({ head: { format: FORMAT, started: new Date(T0).toISOString(), clockCorrMs: 0 },
    rows: seconds(5, (i) => row({ captureFps: 30 + i })) }));
  // the viewer started 3 s into the sender's time; its clock is 1000 ms ahead of the sender's
  const b = parseLog(renderLog({ head: { format: FORMAT, started: new Date(T0 + 4000).toISOString(), clockCorrMs: 1000 },
    rows: seconds(2, (i) => row({ shownFps: 20 + i })) }));
  const m = mergeLogs(a, b);
  assert.equal(m.format, FORMAT);
  assert.ok(m.columns[0] === 't' && m.columns.includes('s.cap.fps') && m.columns.includes('v.bridge.dec.fps'));
  const at = (t) => m.rows.find((r) => r[0] === t);
  const col = (name) => m.columns.indexOf(name);
  assert.equal(at(3)[col('v.bridge.dec.fps')], 20, 'the viewer\'s first second is the sender\'s third');
  assert.equal(at(4)[col('v.bridge.dec.fps')], 21);
  assert.equal(at(0)[col('v.bridge.dec.fps')], null, 'before the viewer joined: empty');
  assert.equal(at(4)[col('s.cap.fps')], 34);
});

test('tools/streamlog-merge reads two logs and prints the merged series', () => {
  const tool = fileURLToPath(new URL('../../tools/streamlog-merge.mjs', import.meta.url));
  const dir = fileURLToPath(new URL('.', import.meta.url));
  const T0 = Date.parse('2026-12-01T10:00:00.000Z');
  const sender = renderLog({ head: { format: FORMAT, started: new Date(T0).toISOString(), clockCorrMs: 0 }, rows: seconds(3, () => row({ captureFps: 30 })) });
  const viewer = renderLog({ head: { format: FORMAT, started: new Date(T0).toISOString(), clockCorrMs: 0 }, rows: seconds(3, () => row({ shownFps: 29 })) });
  const tmp = mkdtempSync(join(tmpdir(), 'streamlog-merge-'));
  try {
    writeFileSync(join(tmp, 'a.json'), sender);
    writeFileSync(join(tmp, 'b.json'), viewer);
    const out = JSON.parse(execFileSync(process.execPath, [tool, join(tmp, 'a.json'), join(tmp, 'b.json')]).toString());
    assert.equal(out.format, FORMAT);
    assert.equal(out.rows.length, 3);
  } finally {
    rmSync(tmp, { recursive: true, force: true });
  }
  void dir;
});

test('the tile shows the verdict in one line, in the window', () => {
  assert.match(statsSrc, /verdict/, 'the tile computes a verdict');
  assert.match(statsSrc, /call\.st\.verdict\./, 'and shows its name');
});
