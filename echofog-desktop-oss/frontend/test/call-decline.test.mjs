import { chatsSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// CALL-RING-ALL-DEVICES: only the "decline" button refuses a call at the core; a ring that times out, is answered
// elsewhere or is cleared by the app says nothing to the caller.
const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const java = (n) => read(`../../../echofog-android-oss/app/src/main/java/org/echofog/android/${n}.java`);

test('the button of the window refuses at the core, the other ways of putting a ring down do not', () => {
  assert.match(read('../src/lib/components/ui/CallOverlay.svelte'), /class="round decline"[^>]*on:click=\{refuseIncomingCall\}/);
  const store = read('../src/lib/stores/call.store.js');
  const of = (name) => {
    const at = store.indexOf(`export function ${name}(`);
    return store.slice(at, store.indexOf('\n}', at));
  };
  assert.match(of('refuseIncomingCall'), /App\.DeclineCall\(/);
  assert.doesNotMatch(of('declineIncomingCall'), /DeclineCall/);
  assert.equal(store.match(/DeclineCall\(/g).length, 1);
  assert.doesNotMatch(chatsSource(), /refuseIncomingCall|DeclineCall/);
});

test('on the phone the two buttons refuse at the core, "answered elsewhere" does not', () => {
  assert.match(java('RingActivity'), /CallHost\.get\(\)\.refuse\(callId\)/);
  assert.match(java('RingReceiver'), /CallHost\.get\(\)\.refuse\(/);
  const host = java('CallHost');
  assert.match(host, /void refuse\(String callId\)[\s\S]{0,300}"DeclineCall"/);
  assert.equal(host.match(/"DeclineCall"/g).length, 1);
  const elsewhere = host.slice(host.indexOf('private void elsewhere('));
  assert.doesNotMatch(elsewhere.slice(0, elsewhere.indexOf('\n    }')), /refuse|DeclineCall/);
});
