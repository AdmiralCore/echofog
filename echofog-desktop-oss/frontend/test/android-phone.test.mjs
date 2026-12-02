import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createPhone } from '../src/lib/android/phone.js';

// ANDROID-UI-1: the first screens of the Android app — the country and the entry node (the desktop's
// cards) and, until the desktop's chats work there, a short screen of contacts and messages.

// a core as the bridge offers it: only the methods of the phone's allow list
function fakeCore() {
  const core = {
    calls: [],
    link: null,
    contacts: [],
    history: {},
    waiting: [],
    App: {
      PhoneSelf: async () => 'me',
      PhoneContactLink: async () => {
        core.calls.push('link');
        if (!core.link) throw new Error('Ссылка появится после подключения к входному узлу');
        return core.link;
      },
      PhoneContacts: async () => core.contacts.map((c) => ({ ...c })),
      PhoneAddContact: async (link) => {
        if (link !== 'echofog://good') throw new Error('Ссылка не подходит');
        const c = { node: 'peer', alias: '' };
        core.contacts.push(c);
        return c;
      },
      PhoneHistory: (node) => new Promise((resolve) => {
        const answer = () => resolve([...(core.history[node] || [])]);
        if (core.hold) core.waiting.push(answer);
        else answer();
      }),
      PhoneSend: async (node, text) => {
        if (core.sendFails) throw new Error('Сообщение не отправлено');
        (core.history[node] ||= []).push({ id: String(core.calls.push('send')), mine: true, text, ts: 1 });
      },
    },
  };
  return core;
}

function watched(core) {
  let state;
  const phone = createPhone(core.App, (s) => { state = s; });
  return { phone, state: () => state };
}

test('a refresh shows the account and its contacts, and why there is no link yet', async () => {
  const core = fakeCore();
  const { phone, state } = watched(core);
  await phone.refresh();
  assert.equal(state().self, 'me');
  assert.deepEqual(state().contacts, []);
  assert.equal(state().link, '');
  assert.match(state().linkError, /после подключения/);
  core.link = 'echofog://mine';
  await phone.refresh();
  assert.equal(state().link, 'echofog://mine');
  assert.equal(state().linkError, '');
});

test('a contact is added by a link and its chat opens; a bad link changes nothing', async () => {
  const core = fakeCore();
  const { phone, state } = watched(core);
  await assert.rejects(phone.add('echofog://bad'), /не подходит/);
  assert.deepEqual(state()?.contacts ?? [], []);
  await phone.add('  echofog://good\n');
  assert.deepEqual(state().contacts, [{ node: 'peer', alias: '' }]);
  assert.equal(state().open, 'peer');
});

test('a message is sent to the open chat and shown; one that fails is reported', async () => {
  const core = fakeCore();
  const { phone, state } = watched(core);
  await phone.openChat('peer');
  phone.type('hello');
  await phone.send();
  assert.deepEqual(state().messages.map((m) => [m.mine, m.text]), [[true, 'hello']]);
  core.sendFails = true;
  phone.type('lost');
  await assert.rejects(phone.send(), /не отправлено/);
  assert.equal(state().messages.length, 1);
});

test('the answer for a chat that was left never shows in another one', async () => {
  const core = fakeCore();
  core.history = { a: [{ id: '1', mine: false, text: 'from a', ts: 1 }], b: [] };
  const { phone, state } = watched(core);
  core.hold = true;
  const first = phone.openChat('a');
  const second = phone.openChat('b');
  assert.deepEqual(state().messages, [], 'a chat opens empty, not with the messages of another');
  while (core.waiting.length < 2) await new Promise((r) => setImmediate(r));
  core.waiting[1]();
  core.waiting[0](); // the left chat answers last
  await Promise.all([first, second]);
  assert.equal(state().open, 'b');
  assert.deepEqual(state().messages, []);
});

test('the phone screen is what Android shows, with the desktop cards for the way into the network', () => {
  const src = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');
  const root = src('App.svelte');
  assert.match(root, /window\.__efandroid/);
  assert.match(root, /<PhoneHome \/>/);
  // the desktop's start asks for profiles and a password: a phone has neither
  assert.match(root, /onMount\(\(\) => \{[\s\S]*if \(!phone\) boot\(\);/); // the auto-lock listener (SEC-REST-1) stands in the same hook
  const home = src('lib/views/PhoneHome.svelte');
  for (const card of ['CountryCard', 'BootstrapCard', 'AndroidConnectionCard']) {
    assert.match(home, new RegExp(`<${card} />`), card);
  }
});

test('no screen of the phone asks the core for a recovery phrase', () => {
  const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
  for (const file of ['android/phone.js', 'views/PhoneHome.svelte', 'components/CountryCard.svelte', 'components/BootstrapCard.svelte']) {
    assert.doesNotMatch(src(file), /App\.(Register|Recover|CheckRecoveryPhrase|ExportTonRecoveryPhrase)/, file);
  }
});

test('a country the host did not confirm is not left selected', () => {
  const card = readFileSync(new URL('../src/lib/components/CountryCard.svelte', import.meta.url), 'utf8');
  assert.match(card, /bind:this=\{select\}/);
  assert.match(card, /select\.value = st\?\.code \|\| ''/);
});

test('the texts of the phone screen exist in English and in Russian', async () => {
  const ns = (await import('../src/lib/i18n/ns/android.js')).default;
  const keys = Object.keys(ns.en).sort();
  assert.deepEqual(Object.keys(ns.ru).sort(), keys);
  const used = readFileSync(new URL('../src/lib/views/PhoneHome.svelte', import.meta.url), 'utf8')
    .matchAll(/\$t\('(android\.[A-Za-z]+)'/g);
  let n = 0;
  for (const [, k] of used) { n++; assert.ok(ns.en[k], k); }
  assert.ok(n >= 8, 'the screen names its texts');
});

test('what is typed for one chat is never sent to another', async () => {
  const core = fakeCore();
  const sent = [];
  core.App.PhoneSend = async (node, text) => { sent.push([node, text]); };
  const { phone, state } = watched(core);
  await phone.openChat('a');
  phone.type('for a');
  assert.equal(state().draft, 'for a');
  await phone.openChat('b');
  assert.equal(state().draft, '', 'another chat starts with its own draft');
  await phone.send();
  assert.deepEqual(sent, [], 'there was nothing typed for b');
  await phone.openChat('a');
  assert.equal(state().draft, 'for a', 'the draft waits for its chat');
  await phone.send();
  assert.deepEqual(sent, [['a', 'for a']]);
  assert.equal(state().draft, '');
});

test('a message is not sent twice while it is on its way, and what is typed meanwhile stays', async () => {
  const core = fakeCore();
  const sent = [];
  let arrive;
  core.App.PhoneSend = (node, text) => new Promise((resolve) => { sent.push([node, text]); arrive = resolve; });
  const { phone, state } = watched(core);
  await phone.openChat('a');
  phone.type('once');
  const first = phone.send();
  assert.equal(state().sending, true);
  await phone.send();
  await phone.openChat('b');
  phone.type('for b');
  assert.equal(state().sending, true, 'opening a chat does not free the send');
  arrive();
  await first;
  assert.deepEqual(sent, [['a', 'once']]);
  assert.equal(state().sending, false);
  assert.equal(state().draft, 'for b');
});

test('a failed send keeps what was typed', async () => {
  const core = fakeCore();
  core.sendFails = true;
  const { phone, state } = watched(core);
  await phone.openChat('a');
  phone.type('kept');
  await assert.rejects(phone.send(), /не отправлено/);
  assert.equal(state().draft, 'kept');
  assert.equal(state().sending, false);
});

test('the error of a refresh goes away with the next refresh that works', async () => {
  const core = fakeCore();
  const contacts = core.App.PhoneContacts;
  core.App.PhoneContacts = async () => { throw new Error('the core did not start in time'); };
  const { phone, state } = watched(core);
  await phone.refresh();
  assert.match(state().refreshError, /did not start/);
  core.App.PhoneContacts = contacts;
  await phone.refresh();
  assert.equal(state().refreshError, '');
});

test('the screen takes the draft and the send of the open chat from the module', () => {
  const home = readFileSync(new URL('../src/lib/views/PhoneHome.svelte', import.meta.url), 'utf8');
  assert.match(home, /value=\{st\.draft\}/);
  assert.match(home, /phone\.type\(/);
  assert.match(home, /disabled=\{st\.sending \|\| !st\.draft\.trim\(\)\}/);
  assert.match(home, /st\.refreshError/);
});

test('the contact link is read again from time to time: it changes with the entry node and expires', async () => {
  const core = fakeCore();
  let clock = 1000;
  let state;
  const phone = createPhone(core.App, (s) => { state = s; }, { now: () => clock });
  const asked = () => core.calls.filter((c) => c === 'link').length;
  core.link = 'echofog://first';
  await phone.refresh();
  await phone.refresh();
  assert.equal(asked(), 1, 'not at every refresh');
  core.link = 'echofog://second';
  clock += 30_000;
  await phone.refresh();
  assert.equal(state.link, 'echofog://second');
  // the entry node is gone: the old link leads nowhere and must not stay to be copied
  core.link = null;
  clock += 30_000;
  await phone.refresh();
  assert.equal(state.link, '');
  assert.match(state.linkError, /после подключения/);
  core.link = 'echofog://third';
  await phone.refresh();
  assert.equal(state.link, 'echofog://third', 'while there is none it is asked every time');
});

test('a link that takes long to read holds back neither the contacts nor the messages', async () => {
  const core = fakeCore();
  core.contacts = [{ node: 'peer', alias: '' }];
  core.history = { peer: [{ id: '1', mine: false, text: 'hello', ts: 1 }] };
  let answer;
  core.App.PhoneContactLink = () => new Promise((resolve) => { answer = resolve; });
  const { phone, state } = watched(core);
  await phone.openChat('peer');
  const refresh = phone.refresh();
  while (!answer) await new Promise((r) => setImmediate(r));
  assert.deepEqual(state().contacts, [{ node: 'peer', alias: '' }]);
  assert.equal(state().messages.length, 1);
  answer('echofog://late');
  await refresh;
  assert.equal(state().link, 'echofog://late');
});
