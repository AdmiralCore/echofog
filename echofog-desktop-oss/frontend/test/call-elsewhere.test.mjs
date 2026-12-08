import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { answeredElsewhere } from '../src/lib/callelsewhere.js';

// MULTIDEVICE-3-SYNC: a call answered on another device of the account stops ringing here.
test('a call answered elsewhere does not ring, also when the word beats the ring', () => {
  const gone = answeredElsewhere(2);
  assert.equal(gone.has('a'), false);
  gone.add('a');
  assert.equal(gone.has('a'), true);
  gone.add('b');
  gone.add('c');
  assert.equal(gone.has('a'), false, 'bounded: the oldest goes');
  assert.equal(gone.has('c'), true);
});

test('the call store stops the ring on call:elsewhere and sends no refusal', () => {
  const store = readFileSync(new URL('../src/lib/stores/call.store.js', import.meta.url), 'utf8');
  const on = store.slice(store.indexOf("EventsOn('call:elsewhere'"));
  const body = on.slice(0, on.indexOf('\n        });'));
  assert.match(body, /stopRingtone\(\)/);
  assert.match(body, /incomingCall\.set\(null\)/);
  assert.doesNotMatch(body, /decline|Decline/);
  assert.match(store, /if \(elsewhere\.has\(ev\.callId\)\) return;[\s\S]{0,80}incomingCall\.set\(\{/);
});
