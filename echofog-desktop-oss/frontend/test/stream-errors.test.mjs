import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// A refused screen share, a quality the uplink cannot carry, a watch of a stream that is over:
// the person gets a short translated line, never the core's technical text ("call: ...",
// "node: ..."). The one case that keeps its own words is a sentence the core wrote for people.

const SERVICE = readFileSync(new URL('../src/lib/services/call.service.js', import.meta.url), 'utf8');
const { streamErrorMessage } = await import('../src/lib/call-errors.js');

const tr = (key) => key;
const raw = (s) => new Error(s);

test('a stream that does not fit the declared uplink says so', () => {
  assert.equal(streamErrorMessage(raw('call: insufficient upload: 2160p60 needs 35000 kbps, available 12000 kbps'), tr), 'call.err.streamUpload');
});

test('a stream outside a call says a call is needed', () => {
  assert.equal(streamErrorMessage(raw('call: not in a call'), tr), 'call.err.notInCall');
});

test('an ended stream says it is over', () => {
  assert.equal(streamErrorMessage(raw('call: no local stream'), tr), 'call.err.streamGone');
  assert.equal(streamErrorMessage(raw('call: stream s1 not found'), tr), 'call.err.streamGone');
});

test('anything else is a translated stream failure, not the core text', () => {
  assert.equal(streamErrorMessage(raw('node: closed'), tr), 'call.err.streamFailed');
  assert.equal(streamErrorMessage(raw('2 errors: stream: 1, node: 1'), tr), 'call.err.streamFailed');
  assert.equal(streamErrorMessage(raw('node: closed'), tr, 'call.err.watch'), 'call.err.watch');
});

test('the service puts no raw core message into streamError or a watch notice', () => {
  assert.doesNotMatch(SERVICE, /streamError:\s*String\(/, 'a raw message reaches the call stage');
  assert.match(SERVICE, /streamError:\s*streamErrorMessage\(/, 'stream errors are translated');
  assert.match(SERVICE, /streamErrorMessage\(err, tr, 'call\.err\.watch'\)/, 'a failed watch is translated too');
  assert.match(SERVICE, /import \{ callErrorMessage, streamErrorMessage \} from '\.\.\/call-errors\.js'/, 'the service uses the translator');
});
