import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { rates } from '../src/lib/services/streamrates.js';
import call from '../src/lib/i18n/ns/call.js';

// CAPTURE-FIX-2: a screen that does not change is not a capture that is stuck. The app's own capture
// sends a repeat every 100 ms of a still picture; the window now says so instead of showing "fps 10".
const snap = (at, captured, encoded, repeats) => ({
  at,
  browser: { captured, encoded, frames: encoded, repeats, bytes: 0, packets: 0 },
  node: {},
});

test('a still screen: capture 2, repeats 9 reads as "screen does not change", not as a problem', () => {
  const r = rates(snap(0, 100, 100, 50), snap(1000, 102, 111, 59), true);
  assert.equal(r.captureFps, 2);
  assert.equal(r.repeatFps, 9);
  assert.equal(r.fps, 11);
  assert.equal(r.idle, true);
  assert.equal(r.bad, false);
});

test('moving picture, or no repeats, is not "still"', () => {
  assert.equal(rates(snap(0, 0, 0, 0), snap(1000, 120, 121, 1), true).idle, false);
  assert.equal(rates(snap(0, 0, 0, 0), snap(1000, 2, 2, 0), true).idle, false);
  assert.equal(rates(snap(0, 0, 0, 0), snap(1000, 2, 11, 9), false).idle, false, 'only the own stream');
});

test('the log has a repeatFps column next to captureFps, and the window has its caption in ru and en', () => {
  // streamlog.js pulls in the whole app, so its column list is read from the source
  const log = readFileSync(new URL('../src/lib/services/streamlog.js', import.meta.url), 'utf8');
  assert.match(log, /'captureFps', 'repeatFps', 'encodedFps'/);
  for (const lang of ['en', 'ru']) assert.ok(call[lang]['call.st.still'], lang);
  assert.match(call.ru['call.st.still'], /Экран не меняется/);
  const view = readFileSync(new URL('../src/lib/components/call/StreamStats.svelte', import.meta.url), 'utf8');
  assert.match(view, /now\.idle/);
  assert.match(view, /call\.st\.still/);
});

// CAPTURE-FIX-2b: the edge of "still": 2 captured frames a second is still, 3 is a picture that moves.
test('the still caption stops at 3 captured frames a second', () => {
  assert.equal(rates(snap(0, 0, 0, 0), snap(1000, 2, 11, 9), true).idle, true);
  assert.equal(rates(snap(0, 0, 0, 0), snap(1000, 3, 12, 9), true).idle, false);
});
