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
  const off = win.runtime.EventsOnMultiple('message:state', (d) => got.push(['a', d]), -1);
  win.runtime.EventsOnMultiple('message:state', (d) => got.push(['once', d]), 1);
  win.runtime.EventsOnMultiple('message:state', () => { throw new Error('a listener failed'); }, -1);
  win.runtime.EventsOnMultiple('peer:state', (d) => got.push(['p', d]), -1);
  b.event('{"event":"message:state","data":{"rev":1}}');
  off();
  b.event('{"event":"message:state","data":{"rev":2}}');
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

test('the screen of a call asks the host for the accepted ring and for the sound', async () => {
  const asked = [];
  const answers = { 'call.accepted': '{"callId":"c","coordinator":"k","from":"f","name":"Аня"}', 'call.route': '{"route":"earpiece"}', 'call.speaker': '{"route":"speaker"}', 'call.earpiece': '{"route":"earpiece"}' };
  const b = fakeBridge(() => Promise.resolve(''));
  b.host = (what) => { asked.push(what); return Promise.resolve(answers[what]); };
  const win = { __efbridge: b };
  installShim(win, { unavailable: () => 'no' });
  assert.equal((await win.__efandroid.call.accepted()).callId, 'c');
  assert.deepEqual(await win.__efandroid.call.route(), { route: 'earpiece' });
  assert.deepEqual(await win.__efandroid.call.speaker(true), { route: 'speaker' });
  assert.deepEqual(await win.__efandroid.call.speaker(false), { route: 'earpiece' });
  assert.deepEqual(asked, ['call.accepted', 'call.route', 'call.speaker', 'call.earpiece']);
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

// E19-2d: the phone's event of a changed chat is a signal without texts; the adapter reads the data by call
// and gives the screens what the desktop sends them.
function chatWorld({ rows = [], messages = {}, slow = () => null } = {}) {
  let inflight = 0; // the calls to the bridge that have not answered yet
  const b = fakeBridge(async (name, args) => {
    inflight++;
    try {
      const a = JSON.parse(args);
      if (name === 'ChatList') { await slow(); return JSON.stringify(rows); }
      if (name === 'ChatMessage') {
        if (!messages[a[1]]) throw new Error('no such message');
        return JSON.stringify(messages[a[1]]);
      }
      return 'null';
    } finally {
      inflight--;
    }
  });
  const win = { __efbridge: b };
  installShim(win, opts);
  const got = [];
  const signal = (data) => b.event(JSON.stringify({ source: 'chat', kind: 'chat.changed', event: 'conv:change', data }));
  // everything that was asked has been answered and nothing new came for a few turns of the loop: no wall-clock wait, so a
  // slow machine cannot end it early
  const settled = async () => {
    for (let quiet = 0; quiet < 5;) {
      await new Promise((done) => setImmediate(done));
      quiet = inflight === 0 ? quiet + 1 : 0;
    }
  };
  return { b, win, got, signal, settled, listen: () => win.runtime.EventsOnMultiple('conv:change', (d) => got.push(d), -1) };
}

const dmRef = { kind: 'dm', id: 'a', channel: '' };
const dmRow = { ref: { kind: 'dm', id: 'a' }, name: 'Анна', unread: 1, last: { id: 'm1', text: 'hi' } };

test('a changed chat reaches the screens as the desktop sends it: the row and the messages read by call', async () => {
  const w = chatWorld({ rows: [{ ref: { kind: 'dm', id: 'z' } }, dmRow], messages: { m1: { id: 'm1', text: 'hi' } } });
  w.listen();
  w.signal({ ref: dmRef, rev: 3, reload: false, ids: ['m1', 'gone'] });
  await w.settled();
  assert.deepEqual(w.got, [{ ref: dmRef, conversation: dmRow, messages: [{ id: 'm1', text: 'hi' }], reload: false, rev: 3 }]);
});

test('changes reach the screens in the order they happened', async () => {
  // the first read waits until the test lets it go, after both changes have come: the second must not pass it
  let n = 0;
  let open;
  const gate = new Promise((go) => { open = go; });
  const w = chatWorld({ rows: [dmRow], slow: () => (n++ ? null : gate) });
  w.listen();
  w.signal({ ref: dmRef, rev: 1, ids: [] });
  w.signal({ ref: dmRef, rev: 2, ids: [] });
  await new Promise((done) => setImmediate(done));
  open();
  await w.settled();
  assert.deepEqual(w.got.map((d) => d.rev), [1, 2]);
});

test('a change of very many messages asks the screen to read the chat again', async () => {
  const w = chatWorld({ rows: [dmRow] });
  w.listen();
  w.signal({ ref: dmRef, rev: 4, ids: Array.from({ length: 200 }, (_, i) => 'm' + i) });
  await w.settled();
  assert.equal(w.got[0].reload, true);
  assert.deepEqual(w.got[0].messages, []);
  assert.deepEqual(w.b.calls.map((c) => c[0]), ['ChatList']);
});

test('a change of a chat that is not listed, or that nobody listens to, is dropped, and the next one still comes', async () => {
  const w = chatWorld({ rows: [dmRow] });
  w.signal({ ref: dmRef, rev: 1, ids: [] });
  await w.settled();
  assert.deepEqual(w.b.calls, [], 'nobody listens: nothing is read');
  w.listen();
  w.signal({ ref: { kind: 'dm', id: 'nobody', channel: '' }, rev: 2, ids: [] });
  w.signal({ ref: dmRef, rev: 3, ids: [] });
  await w.settled();
  assert.deepEqual(w.got.map((d) => d.rev), [3]);
});

test('the other events of the phone reach the screens as they are', async () => {
  const w = chatWorld();
  const seen = [];
  w.win.runtime.EventsOnMultiple('v2:link', (d) => seen.push(d), -1);
  w.b.event(JSON.stringify({ source: 'node', kind: 'link.changed', event: 'v2:link', data: {} }));
  assert.deepEqual(seen, [{}]);
});

test('Android shows the desktop screens: no screen and no calls of its own', async () => {
  const { readFileSync, existsSync } = await import('node:fs');
  const url = (p) => new URL('../src/' + p, import.meta.url);
  const root = readFileSync(url('App.svelte'), 'utf8');
  assert.doesNotMatch(root, /Phone|__efandroid/);
  assert.match(root, /onMount\(\(\) => \{[\s\S]*boot\(\);/);
  assert.equal(existsSync(url('lib/views/PhoneHome.svelte')), false);
  assert.equal(existsSync(url('lib/android/phone.js')), false);
  const settings = readFileSync(url('lib/views/Settings.svelte'), 'utf8');
  for (const card of ['CountryCard', 'BootstrapCard', 'AndroidConnectionCard']) {
    assert.match(settings, new RegExp(`<${card} />`), card);
  }
  for (const card of ['CountryCard', 'BootstrapCard']) {
    assert.doesNotMatch(readFileSync(url(`lib/components/${card}.svelte`), 'utf8'), /App\.(Register|Recover|CheckRecoveryPhrase|ExportTonRecoveryPhrase)/, card);
  }
  const card = readFileSync(url('lib/components/CountryCard.svelte'), 'utf8');
  assert.match(card, /bind:this=\{select\}/);
  assert.match(card, /select\.value = st\?\.code \|\| ''/);
});

// E19-CALL-HOST-1: a screen of a call reads its slots and the roster again too.
test('lost events make the screen of a call read the roster and the slots', async () => {
  const roster = { callId: 'c', self: 'me', coordinator: 'it', members: ['it', 'me'] };
  const slots = [{ slot: 'a0', kind: 'audio', peer: 'it', streamId: 'voice', active: true }];
  const asked = [];
  const b = fakeBridge(async (name) => {
    asked.push(name);
    if (name === 'GetCallRoster') return JSON.stringify(roster);
    return name === 'GetCallSlots' ? JSON.stringify(slots) : '[]';
  });
  const win = { __efbridge: b };
  installShim(win, opts);
  const lost = () => b.event(JSON.stringify({ source: 'mobile', kind: 'events.lost', event: 'efbridge:resync', data: {} }));
  const settled = () => new Promise((r) => setTimeout(r, 20));
  lost();
  await settled();
  assert.deepEqual(asked, [], 'no screen of a call: the core is not asked');
  const got = [];
  win.runtime.EventsOnMultiple('call:resync', (d) => got.push(d), -1);
  lost();
  await settled();
  assert.deepEqual(got, [{ roster, slots }]);
});

// E19-2f: after events were lost (a full queue, or a window that slept) the screens read again.
test('lost events make the screens read every chat and the way into the network again', async () => {
  const rows = [dmRow, { ref: { kind: 'group', id: 'g' }, name: 'Место' }];
  const w = chatWorld({ rows });
  w.listen();
  const link = [];
  w.win.runtime.EventsOnMultiple('v2:link', (d) => link.push(d), -1);
  w.b.event(JSON.stringify({ source: 'mobile', kind: 'events.lost', event: 'efbridge:resync', data: {} }));
  await w.settled();
  assert.deepEqual(w.got, rows.map((r) => ({ ref: r.ref, conversation: r, messages: [], reload: true, rev: 0 })));
  assert.deepEqual(link, [{}]);
});
