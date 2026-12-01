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
  // a link once made is not asked for again: making one costs the core work
  await phone.refresh();
  assert.equal(core.calls.filter((c) => c === 'link').length, 2);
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
  await phone.send('hello');
  assert.deepEqual(state().messages.map((m) => [m.mine, m.text]), [[true, 'hello']]);
  core.sendFails = true;
  await assert.rejects(phone.send('lost'), /не отправлено/);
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
  assert.match(root, /onMount\(\(\) => \{ if \(!phone\) boot\(\); \}\)/);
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
