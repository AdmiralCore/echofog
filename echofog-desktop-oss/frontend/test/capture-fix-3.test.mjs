import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { rates } from '../src/lib/services/streamrates.js';

// CAPTURE-FIX-3b item 4: the send steps and the superseded frames of the app's own capture reach the rates and the log.
test('the superseded frames a second, and the send steps of the last second, come into the rates', () => {
  const a = { at: 1000, browser: { captured: 100, superseded: 10 } };
  const b = { at: 2000, browser: { captured: 220, superseded: 13, steps: { convertAvgMs: 1.5, encodeAvgMs: 6.2, encodeMaxMs: 19.8, loopBusyPct: 42, sends: 118 } } };
  const r = rates(a, b, true);
  assert.equal(r.supersededFps, 3, 'three frames overwritten in the second');
  assert.equal(r.encodeAvgMs, 6.2);
  assert.equal(r.encodeMaxMs, 19.8);
  assert.equal(r.loopBusyPct, 42);
});

test('the stream log has columns for the superseded frames and the send steps', () => {
  const log = readFileSync(new URL('../src/lib/services/streamlog2.js', import.meta.url), 'utf8');
  for (const c of ['cap.supersededFps', 'cap.encodeAvgMs', 'cap.encodeMaxMs', 'cap.loopBusyPct']) {
    assert.ok(log.includes("'" + c + "'"), c);
  }
});
