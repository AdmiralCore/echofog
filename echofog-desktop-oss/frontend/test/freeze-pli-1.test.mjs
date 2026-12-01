import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// FREEZE-PLI-1 (frontend): the window's stuck decoder asks the core for a key picture of each stream it shows; the
// request goes to the core, which sends it up the stream's tree (the core's own limit, one a second per stream).
const service = readFileSync(new URL('../src/lib/services/call.service.js', import.meta.url), 'utf8');

test('requestKeyframe asks the core for each stream on the window, not an unnamed request', () => {
  const s = service.indexOf('  requestKeyframe() {');
  assert.ok(s >= 0, 'the method exists');
  const body = service.slice(s, service.indexOf('\n  }\n', s) + 4);
  assert.match(body, /RequestCallKeyframe\??\.?\(/, 'the core is asked');
  assert.match(body, /\[data-stream\]/, 'for the streams this window shows');
  assert.doesNotMatch(body, /RequestCallKeyframe\(\)/, 'never an unnamed request');
});
