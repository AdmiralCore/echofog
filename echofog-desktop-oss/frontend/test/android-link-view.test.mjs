import { test } from 'node:test';
import assert from 'node:assert/strict';
import { installShim } from '../src/lib/android/bridge.js';

// PHONE-LINK-VIEW-1: a link another app opened with VIEW reaches the window, which opens its dialog and
// does nothing by itself: the link is only given to the screens, and no call of the core goes out.

function bridgeWith(pending) {
  const calls = [];
  const asked = [];
  let deliver = () => {};
  return {
    calls,
    asked,
    event: (json) => deliver(json),
    call(name, args) { calls.push([name, args]); return Promise.resolve('null'); },
    host(name) { asked.push(name); return Promise.resolve(name === 'link.start' ? JSON.stringify(pending.shift() || '') : 'null'); },
    onEvent(fn) { deliver = fn; },
    openURL() {},
  };
}
const opts = { unavailable: () => 'n/a' };

test('the link that started the app is read from the host, not from the core', async () => {
  const b = bridgeWith(['echofog://join?card=abc']);
  const win = { __efbridge: b };
  installShim(win, opts);
  assert.equal(await win.go.main.App.TakeStartLink(), 'echofog://join?card=abc');
  assert.equal(await win.go.main.App.TakeStartLink(), '', 'given once');
  assert.deepEqual(b.calls, [], 'the core was not called');
});

test('a link that reaches the open app opens the dialog and nothing else', async () => {
  const b = bridgeWith(['echofog://join?card=abc']);
  const win = { __efbridge: b };
  installShim(win, opts);
  const got = [];
  win.runtime.EventsOnMultiple('link:open', (d) => got.push(d), -1);
  b.event(JSON.stringify({ event: 'link:open', data: 'echofog://join?card=abc' }));
  await new Promise((r) => setTimeout(r, 0));
  assert.deepEqual(got, ['echofog://join?card=abc']);
  assert.deepEqual(b.calls, [], 'no call of the core without the person pressing a button');
  assert.ok(b.asked.includes('link.start'), 'the host copy of the link is dropped, so it does not open again');
});

test('a link event with no text is not passed on', async () => {
  const b = bridgeWith([]);
  const win = { __efbridge: b };
  installShim(win, opts);
  const got = [];
  win.runtime.EventsOnMultiple('link:open', (d) => got.push(d), -1);
  for (const data of [undefined, null, 5, { a: 1 }, ['x']]) b.event(JSON.stringify({ event: 'link:open', data }));
  await new Promise((r) => setTimeout(r, 0));
  assert.deepEqual(got, []);
  assert.deepEqual(b.calls, []);
});
