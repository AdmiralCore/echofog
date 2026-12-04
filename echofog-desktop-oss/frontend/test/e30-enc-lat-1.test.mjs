import { test } from 'node:test';
import assert from 'node:assert/strict';
import { rates } from '../src/lib/services/streamrates.js';
import { COLS } from '../src/lib/services/streamlog2.js';

// E30-ENC-LAT-1: the stream log shows the encoder's latency of each second next to the state of the graphics card.
const NAMES = ['cap.encReadyP95Ms', 'cap.encReadyMaxMs', 'cap.encTakenMaxMs', 'cap.encDepthMax', 'gpu.pstate', 'gpu.clockMHz', 'gpu.memMHz', 'gpu.videoMHz', 'gpu.encPct'];
const row = (steps, gpu) => rates({ at: 1000, browser: { captured: 1 } }, { at: 2000, browser: { captured: 61, steps, gpu } }, true);
const cells = (r) => Object.fromEntries(COLS.filter((c) => NAMES.includes(c.name)).map((c) => [c.name, c.get(r)]));

test('the log carries the encoder latency and the card state of the second', () => {
  const r = row({ readyP95Ms: 7.84, readyMaxMs: 26.31, takenMaxMs: 26.4, depthMax: 2 }, { pstate: 8, clockMHz: 210, memMHz: 405, videoMHz: 555, encPct: 41 });
  assert.deepEqual(cells(r), {
    'cap.encReadyP95Ms': 7.8, 'cap.encReadyMaxMs': 26.3, 'cap.encTakenMaxMs': 26.4, 'cap.encDepthMax': 2,
    'gpu.pstate': 8, 'gpu.clockMHz': 210, 'gpu.memMHz': 405, 'gpu.videoMHz': 555, 'gpu.encPct': 41,
  });
});

test('performance state 0 and an idle encoder are values; what is not measured is an empty cell', () => {
  const r = row({ depthMax: 1 }, { pstate: 0, clockMHz: 1725, memMHz: 7001, videoMHz: 1500, encPct: 0 });
  assert.equal(cells(r)['gpu.pstate'], 0);
  assert.equal(cells(r)['gpu.encPct'], 0);
  assert.equal(cells(r)['cap.encReadyP95Ms'], null);
  const none = cells(row(undefined, undefined));
  assert.deepEqual(Object.values(none), NAMES.map(() => null));
  assert.equal(Object.keys(none).length, NAMES.length);
});

test('the stats of the app capture carry the card state to the log', async () => {
  const { readFileSync } = await import('node:fs');
  const service = readFileSync(new URL('../src/lib/services/call.service.js', import.meta.url), 'utf8');
  assert.match(service, /gpu: n\.gpu\b/);
});
