import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  NOT_ON_ANDROID_CODE, PORT_MESSAGE, createPortBridge, installShim, showNotice,
} from '../src/lib/android/bridge.js';

// ANDROID-APP-1: in the web view of the Android app there is no Wails runtime. One adapter puts the
// bridge where Wails puts window.go and window.runtime, so no screen changes.

function fakeBridge(answer) {
  const calls = [];
  const opened = [];
  let deliver = () => {};
  return {
    calls,
    opened,
    event: (json) => deliver(json),
    call(name, args) {
      calls.push([name, args]);
      return answer(name, args);
    },
    onEvent(fn) { deliver = fn; },
    openURL(url) { opened.push(url); },
  };
}

const opts = { unavailable: () => 'Пока недоступно на Android' };

test('the shim stays away where Wails runs and where there is no bridge', () => {
  const wails = { go: { main: { App: {} } }, __efbridge: fakeBridge(async () => 'null') };
  const own = wails.go;
  assert.equal(installShim(wails, opts), false);
  assert.equal(wails.go, own);
  const browser = {};
  assert.equal(installShim(browser, opts), false);
  assert.equal(browser.go, undefined);
  assert.equal(browser.runtime, undefined);
});

test('a method of App goes to the bridge with its arguments as a JSON array', async () => {
  const b = fakeBridge(async () => '{"id":"7"}');
  const win = { __efbridge: b };
  assert.equal(installShim(win, opts), true);
  const out = await win.go.main.App.ChatSend({ kind: 'dm', id: 'a' }, 'hi', undefined);
  assert.deepEqual(out, { id: '7' });
  assert.deepEqual(b.calls, [['ChatSend', '[{"kind":"dm","id":"a"},"hi",null]']]);
  await win.go.main.App.StopNode();
  assert.deepEqual(b.calls[1], ['StopNode', '[]']);
});

test('App is not a promise and has no methods for symbols', async () => {
  const win = { __efbridge: fakeBridge(async () => 'null') };
  installShim(win, opts);
  assert.equal(win.go.main.App.then, undefined);
  assert.equal(win.go.main.App[Symbol.iterator], undefined);
  assert.equal(await Promise.resolve(win.go.main.App), win.go.main.App);
});

test('a method that is not listed is "not available on Android yet"', async () => {
  const refused = [];
  const b = fakeBridge(async (name) => {
    throw new Error(`bridge: the method is not allowed: "${name}"`);
  });
  const win = { __efbridge: b };
  installShim(win, { ...opts, onRefused: (n) => refused.push(n) });
  await assert.rejects(win.go.main.App.GetProfiles(), (err) => {
    assert.equal(err.code, NOT_ON_ANDROID_CODE);
    assert.equal(err.message, 'Пока недоступно на Android');
    return true;
  });
  assert.deepEqual(refused, ['GetProfiles']);
});

test('another error of the core keeps its text and is no refusal', async () => {
  const refused = [];
  const win = { __efbridge: fakeBridge(async () => { throw new Error('wrong password'); }) };
  installShim(win, { ...opts, onRefused: (n) => refused.push(n) });
  await assert.rejects(win.go.main.App.Login('x'), (err) => err.message === 'wrong password' && !err.code);
  assert.deepEqual(refused, []);
});

test('runtime events reach their listeners until they are switched off', () => {
  const b = fakeBridge(async () => 'null');
  const win = { __efbridge: b };
  installShim(win, opts);
  const got = [];
  const off = win.runtime.EventsOnMultiple('conv:change', (d) => got.push(['a', d]), -1);
  win.runtime.EventsOnMultiple('conv:change', (d) => got.push(['once', d]), 1);
  win.runtime.EventsOnMultiple('conv:change', () => { throw new Error('a listener failed'); }, -1);
  win.runtime.EventsOnMultiple('peer:state', (d) => got.push(['p', d]), -1);
  b.event('{"event":"conv:change","data":{"rev":1}}');
  off();
  b.event('{"event":"conv:change","data":{"rev":2}}');
  win.runtime.EventsOff('peer:state');
  b.event('{"event":"peer:state","data":{}}');
  b.event('{"source":"node","kind":"node.background"}'); // no desktop name: nobody's event
  b.event('not json');
  assert.deepEqual(got, [['a', { rev: 1 }], ['once', { rev: 1 }]]);
});

test('links go to the host and file drop is quietly absent', () => {
  const b = fakeBridge(async () => 'null');
  const win = { __efbridge: b };
  installShim(win, opts);
  win.runtime.BrowserOpenURL('https://example.org/');
  win.runtime.OnFileDrop(() => {});
  win.runtime.OnFileDropOff();
  assert.deepEqual(b.opened, ['https://example.org/']);
});

function fakeWindow() {
  const listeners = [];
  return {
    addEventListener: (type, fn) => { if (type === 'message') listeners.push(fn); },
    post: (ev) => listeners.forEach((fn) => fn(ev)),
  };
}
function fakePort() {
  const sent = [];
  return { sent, postMessage: (m) => sent.push(m), onmessage: null, reply: (data) => port.onmessage({ data }) };
}

test('calls made before the host sends its port wait for it; answers find their call', async () => {
  const win = fakeWindow();
  const bridge = createPortBridge(win);
  const first = bridge.call('A', '[]');
  const port = fakePort();
  port.reply = (data) => port.onmessage({ data });
  win.post({ data: PORT_MESSAGE, ports: [port], source: null });
  const second = bridge.call('B', '["x\\ny"]');
  assert.deepEqual(port.sent, ['1\nA\n[]', '2\nB\n["x\\ny"]']);
  port.reply('ok\n2\n"second"');
  port.reply('err\n1\nit failed:\nfor two lines');
  port.reply('ok\n99\n"nobody asked"');
  assert.equal(await second, '"second"');
  await assert.rejects(first, (e) => e.message === 'it failed:\nfor two lines');
});

test('only the port of the host is taken, and only once', () => {
  const win = fakeWindow();
  const bridge = createPortBridge(win);
  bridge.call('A', '[]').catch(() => {});
  const make = () => { const p = { sent: [], postMessage(m) { this.sent.push(m); }, onmessage: null }; return p; };
  const fromPage = make();
  win.post({ data: PORT_MESSAGE, ports: [fromPage], source: win }); // a script of the page
  const otherText = make();
  win.post({ data: 'hello', ports: [otherText], source: null });
  const host = make();
  win.post({ data: PORT_MESSAGE, ports: [host], source: null });
  const late = make();
  win.post({ data: PORT_MESSAGE, ports: [late], source: null });
  bridge.call('B', '[]').catch(() => {});
  assert.deepEqual(fromPage.sent, []);
  assert.deepEqual(otherText.sent, []);
  assert.deepEqual(late.sent, []);
  assert.deepEqual(host.sent, ['1\nA\n[]', '2\nB\n[]']);
});

test('events of the port go to the listener; a method name cannot break the framing', async () => {
  const win = fakeWindow();
  const bridge = createPortBridge(win);
  const got = [];
  bridge.onEvent((j) => got.push(j));
  const port = { sent: [], postMessage(m) { this.sent.push(m); }, onmessage: null };
  win.post({ data: PORT_MESSAGE, ports: [port], source: null });
  port.onmessage({ data: 'event\n{"event":"x"}' });
  assert.deepEqual(got, ['{"event":"x"}']);
  await assert.rejects(bridge.call('A\n[]', '[]'));
  assert.deepEqual(port.sent, []);
  bridge.openURL('https://example.org/');
  assert.deepEqual(port.sent, ['open\nhttps://example.org/']);
});

test('the notice is put on the page once and as text', () => {
  const kids = [];
  const doc = {
    getElementById: (id) => kids.find((k) => k.id === id) || null,
    createElement: () => ({ style: {}, setAttribute() {} }),
    body: { appendChild: (n) => kids.push(n) },
  };
  showNotice(doc, '<b>Пока недоступно</b>');
  showNotice(doc, 'again');
  assert.equal(kids.length, 1);
  assert.equal(kids[0].textContent, '<b>Пока недоступно</b>');
});

test('the notice exists in English and in Russian', async () => {
  const shell = (await import('../src/lib/i18n/ns/shell.js')).default;
  assert.ok(shell.en['shell.notOnAndroid']);
  assert.ok(shell.ru['shell.notOnAndroid']);
});

test('a core that did not start is reported, with its reason', async () => {
  const down = [];
  const refused = [];
  const win = { __efbridge: fakeBridge(async () => { throw new Error('the core did not start: mobile: store: broken'); }) };
  installShim(win, { ...opts, onRefused: (n) => refused.push(n), onCoreDown: (t) => down.push(t) });
  await assert.rejects(win.go.main.App.GetProfiles(), (e) => e.message === 'the core did not start: mobile: store: broken');
  assert.deepEqual(down, ['mobile: store: broken']);
  assert.deepEqual(refused, []);
  const late = { __efbridge: fakeBridge(async () => { throw new Error('the core did not start in time'); }) };
  installShim(late, { ...opts, onCoreDown: (t) => down.push(t) });
  await assert.rejects(late.go.main.App.GetProfiles());
  assert.deepEqual(down, ['mobile: store: broken', 'in time']);
  const shell = (await import('../src/lib/i18n/ns/shell.js')).default;
  for (const l of ['en', 'ru']) assert.match(shell[l]['shell.androidCoreDown'] || '', /\{error\}/);
});

test('the settings can ask the Android host about staying connected, and nothing else gets it', async () => {
  const asked = [];
  const b = { ...fakeBridge(async () => 'null'), host: async (name) => { asked.push(name); return name === 'connection.off' ? 'false' : 'true'; } };
  const win = { __efbridge: b };
  installShim(win, opts);
  assert.equal(await win.__efandroid.connection(), true);
  assert.equal(await win.__efandroid.setConnection(true), true);
  assert.equal(await win.__efandroid.setConnection(false), false);
  // switching on only asks: the host's own dialog gives the consent
  assert.deepEqual(asked, ['connection', 'connection.ask', 'connection.off']);
  const desktop = { go: { main: { App: {} } }, __efbridge: b };
  installShim(desktop, opts);
  assert.equal(desktop.__efandroid, undefined);
});

test('a host request goes over the port with its own first line', async () => {
  const win = fakeWindow();
  const bridge = createPortBridge(win);
  const port = { sent: [], postMessage(m) { this.sent.push(m); }, onmessage: null };
  win.post({ data: PORT_MESSAGE, ports: [port], source: null });
  const call = bridge.call('A', '[]');
  const ask = bridge.host('connection');
  assert.deepEqual(port.sent, ['1\nA\n[]', 'host\n2\nconnection']);
  port.onmessage({ data: 'ok\n2\ntrue' });
  port.onmessage({ data: 'ok\n1\nnull' });
  assert.equal(await ask, 'true');
  assert.equal(await call, 'null');
});
