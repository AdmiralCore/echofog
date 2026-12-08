import { test } from 'node:test';
import assert from 'node:assert/strict';
import { callErrorMessage } from '../src/lib/call-errors.js';

const tr = (key) => key;

test('a call failure never shows the core text raw', () => {
  assert.equal(callErrorMessage(new Error('app: call layer needs a host with a transport, and a signer'), tr), 'call.err.failed');
  assert.equal(callErrorMessage(new Error('call: no session with the peer'), tr), 'call.err.failed');
  assert.equal(callErrorMessage(null, tr), 'call.err.failed');
});

test('what the core says about a call in words reaches the person', () => {
  assert.equal(callErrorMessage(new Error('Скрытый режим требует адреса для приглашений в настройках сети'), tr),
    'Скрытый режим требует адреса для приглашений в настройках сети');
});

test('known call states have their own line', () => {
  assert.equal(callErrorMessage(new Error('v2 calls are off: app: call layer needs a host'), tr), 'call.err.unavailable');
  assert.equal(callErrorMessage(new Error('app: already in a call'), tr), 'call.err.busy');
});
