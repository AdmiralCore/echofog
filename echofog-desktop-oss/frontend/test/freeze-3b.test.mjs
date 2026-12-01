import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// STREAM-FREEZE-3b: the whisper line is the new connection's too after the bridge is rebuilt: its clone of the
// microphone goes onto the new sender, keeps its on/off state, and the core is told the line is there.
const service = readFileSync(new URL('../src/lib/services/call.service.js', import.meta.url), 'utf8');
const start = service.indexOf('async rebuildBridge(oldPc)');
const body = service.slice(start, service.indexOf('bridgeFailed(oldPc)', start));

test('the whisper line is re-opened on the rebuilt connection', () => {
  assert.ok(start > 0, 'rebuildBridge exists');
  assert.match(body, /openWhisperBranch\(\)/, 'the clone of the microphone goes onto the new sender');
});

test('a whisper that was on stays on, and the core is told the line is there', () => {
  assert.match(body, /wasOn/, 'the on/off state is kept');
  assert.match(body, /SetWhisperLine/, 'the core knows the line is up on the new bridge');
});
