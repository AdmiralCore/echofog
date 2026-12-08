import { callSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createLinkKeeper, MAX_AUTO, ATTEMPT_MS } from '../src/lib/medialink.js';
import { createStallWatch, STALL_MS } from '../src/lib/bridgewatch.js';
import { createOverlay, createSnapshots, createToggles, FUNCTION_BUDGET_MS, SLOW_LIMIT } from '../src/lib/overlayfn.js';
import call from '../src/lib/i18n/ns/call.js';

// STREAM-FREEZE-1: the picture does not depend on the functions over it, and a dead link to the core is
// restored (or reported with a way out) instead of leaving a frozen picture or a black tile.

const settle = () => new Promise((r) => setImmediate(r));
const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const service = callSource();
const tile = read('../src/lib/components/call/StreamTile.svelte');

// a keeper with controllable time: wait() and timeout() resolve when the test says so
function keeper(restart) {
  const waits = [];
  const timeouts = [];
  let alive = true;
  let calls = 0;
  let failedAt = 0;
  const k = createLinkKeeper({
    restart: () => { calls++; return restart(calls); },
    alive: () => alive,
    wait: () => new Promise((r) => waits.push(r)),
    timeout: () => new Promise((r) => timeouts.push(r)),
    onFailed: () => failedAt++,
    log: { info() {}, warn() {}, error() {} },
  });
  return {
    k,
    calls: () => calls,
    failedAt: () => failedAt,
    passWait: async () => { const w = waits.shift(); assert.ok(w, 'a pause is waiting'); w(); await settle(); },
    expireTimeout: async () => { const t = timeouts.shift(); assert.ok(t, 'a try is waiting'); t(); await settle(); },
    end: () => { alive = false; },
  };
}

test('a restart that never answers is given up, and the next try is not held up by it', async () => {
  const hang = () => new Promise(() => {}); // the call into the core never returns
  const h = keeper(async (n) => (n === 1 ? hang() : undefined));
  h.k.lost();
  await settle();
  assert.equal(h.calls(), 1);
  await h.expireTimeout(); // the first try has run its time
  await h.passWait();
  assert.equal(h.calls(), 2, 'the second try runs');
});

test('three tries in a row that fail stop the automatic tries and report once', async () => {
  const h = keeper(async () => { throw new Error('no bridge'); });
  h.k.lost();
  await settle();
  for (let i = 0; i < MAX_AUTO - 1; i++) await h.passWait();
  assert.equal(h.calls(), MAX_AUTO);
  assert.equal(h.failedAt(), 1, 'reported once');
  assert.equal(h.k.failed, true);
  await h.passWait().catch(() => {}); // nothing waits any more
  assert.equal(h.calls(), MAX_AUTO, 'no more automatic tries');
});

test('the person\'s retry starts the tries again after a failure, and up() clears it', async () => {
  const h = keeper(async (n) => { if (n <= MAX_AUTO) throw new Error('no'); });
  h.k.lost();
  await settle();
  for (let i = 0; i < MAX_AUTO - 1; i++) await h.passWait();
  assert.equal(h.k.failed, true);
  h.k.retry();
  await settle();
  assert.equal(h.calls(), MAX_AUTO + 1, 'retry makes a try at once');
  assert.equal(h.k.failed, false);
  h.k.up();
  assert.equal(h.k.failed, false);
});

test('the time limit of a try is the one the module names', () => {
  assert.equal(ATTEMPT_MS, 5000);
});

// --- the bridge's liveness ------------------------------------------------------------------------

function clockAt(start = 0) {
  let t = start;
  return { now: () => t, advance: (ms) => { t += ms; } };
}

test('a transport that stops receiving for two seconds is a dead bridge', async () => {
  const c = clockAt();
  let bytes = 100;
  let stalls = 0;
  const w = createStallWatch({ readBytes: async () => bytes, onStall: () => stalls++, now: c.now });
  await w.tick();
  c.advance(STALL_MS - 100);
  await w.tick();
  assert.equal(stalls, 0, 'not yet');
  c.advance(200);
  await w.tick();
  await w.tick();
  assert.equal(stalls, 1, 'reported once');
  bytes = 200;
  c.advance(100);
  await w.tick();
  assert.equal(stalls, 1);
});

test('a quiet picture with a moving transport is not a stall', async () => {
  const c = clockAt();
  let bytes = 0;
  let stalls = 0;
  const w = createStallWatch({ readBytes: async () => (bytes += 50), onStall: () => stalls++, now: c.now });
  for (let i = 0; i < 10; i++) { c.advance(1000); await w.tick(); }
  assert.equal(stalls, 0, 'the consent checks move the bytes all the time');
});

test('a failed read counts as no movement', async () => {
  const c = clockAt();
  let stalls = 0;
  const w = createStallWatch({ readBytes: async () => { throw new Error('closed'); }, onStall: () => stalls++, now: c.now });
  c.advance(STALL_MS + 1);
  await w.tick();
  assert.equal(stalls, 1);
});

// --- the functions over a stream ----------------------------------------------------------------

test('a function that throws is switched off, and the picture (its caller) goes on', () => {
  const off = [];
  const bad = createOverlay({ name: 'comments', draw: () => { throw new Error('boom'); }, onOff: (n, why) => off.push([n, why]) });
  const ok = createOverlay({ name: 'viewers', draw: () => {} });
  assert.doesNotThrow(() => bad.frame());
  assert.equal(bad.frame(), false, 'nothing is drawn once off');
  assert.equal(bad.state, 'off');
  assert.equal(bad.reason, 'error');
  assert.deepEqual(off, [['comments', 'error']]);
  assert.equal(ok.frame(), true, 'the other function still draws');
});

test('a function that is slow is throttled, then switched off with its reason', () => {
  let t = 0;
  const now = () => t;
  const off = [];
  const slow = createOverlay({ name: 'effects', draw: () => { t += FUNCTION_BUDGET_MS + 10; }, now, onOff: (n, why) => off.push(why) });
  let drawn = 0;
  for (let i = 0; i < 20 && slow.state === 'on'; i++) if (slow.frame()) drawn++;
  assert.equal(slow.state, 'off');
  assert.equal(slow.reason, 'budget');
  assert.deepEqual(off, ['budget']);
  assert.ok(drawn <= SLOW_LIMIT + 1, 'it drew only the few slow frames');
});

test('a function switched off by the person comes back when switched on', () => {
  const f = createOverlay({ name: 'photo', draw: () => {} });
  f.disable();
  assert.equal(f.frame(), false);
  f.enable();
  assert.equal(f.frame(), true);
});

test('a frame of a stream is read at most once a second, and concurrent asks share one read', async () => {
  let t = 0;
  let reads = 0;
  const s = createSnapshots({ read: async () => { reads++; return 'frame' + reads; }, minGapMs: 1000, now: () => t });
  const [a, b] = await Promise.all([s.get('x'), s.get('x')]);
  assert.equal(a, 'frame1');
  assert.equal(b, 'frame1');
  assert.equal(reads, 1);
  t = 500;
  assert.equal(await s.get('x'), 'frame1', 'within the second: the cached frame');
  t = 1200;
  assert.equal(await s.get('x'), 'frame2', 'after the second: a new read');
  assert.equal(reads, 2);
});

test('every function has its own switch', () => {
  const tg = createToggles({ photo: false });
  assert.equal(tg.isOn('photo'), false);
  assert.equal(tg.isOn('comments'), true);
  tg.set('comments', false);
  assert.equal(tg.isOn('comments'), false);
  assert.deepEqual(tg.list().map((x) => x.name).sort(), ['comments', 'photo']);
});

// --- the wiring and the texts --------------------------------------------------------------------

test('the call service watches the bridge, restarts it, and tells the tiles', () => {
  assert.match(service, /createShowWatch\(/, 'the stall watch is built for the call');
  assert.match(service, /shownFrames\(\)/, 'it reads what the window shows');
  assert.match(service, /readState: \(\) => pc\.connectionState/, 'and the bridge state');
  assert.match(service, /onFailed: \(\) => this\.rebuildBridge\(pc\)/, 'three failures rebuild the bridge (STREAM-FREEZE-3)');
  assert.match(service, /bridgeRecovering: !s\.bridgeFailed/, 'a loss says the picture is being restored');
  assert.match(service, /retryBridge\(\)/, 'the person can retry');
  assert.match(service, /clearInterval\(this\.stallTimer\)/, 'leaving the call stops the watch');
});

test('a tile says what is happening instead of a frozen picture', () => {
  assert.match(tile, /\$callState\.bridgeRecovering/, 'the tile shows the recovery');
  assert.match(tile, /\$callState\.bridgeFailed/, 'and the failure with a retry');
  assert.match(tile, /callService\.retryBridge\(\)/);
});

test('the recovery texts are in Russian and English, in a neutral form', () => {
  for (const k of ['call.bridge.recovering', 'call.bridge.failed', 'call.bridge.retry']) {
    assert.ok(call.en[k], 'en ' + k);
    assert.ok(call.ru[k], 'ru ' + k);
  }
  assert.doesNotMatch(call.ru['call.bridge.failed'], /(^|[^А-Яа-яЁё])(вы|Вы|ваш[а-я]*|Ваш[а-я]*)([^А-Яа-яЁё]|$)/);
});
