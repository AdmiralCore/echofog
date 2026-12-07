import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { installDom, fakeClock, mount, unmountAll, all, flush } from './ui-harness.mjs';
import { moduleOf } from './hide-stubs.mjs';

// HIDDEN-MODE-UI: the card of the invitations is in the network settings while the VPN is hidden, and on the VPN
// page while it is shown: one of the two. A node that cannot be hidden says why beside the switch.

installDom();
const clock = fakeClock();
globalThis.localStorage = { getItem: () => null, setItem() {} };
globalThis.requestAnimationFrame = (f) => setTimeout(f, 16);
globalThis.document.getElementById = () => null;

const { writable } = await import('./svelte-store-stub.mjs');
const feat = await import('../src/lib/features.js');
const { default: texts } = await import('../src/lib/i18n/ns/access.js');

// the code of the core (AccessNoListenCode); the bridge of Wails rejects with a plain string
const NO_LISTEN = 'access-no-listen';
let refuse = null;
let status;
const own = {
  GetSettings: () => Promise.resolve({ directSocket: false, socketBufferMb: 4 }),
  GetContacts: () => Promise.resolve([]),
  GetAccessStatus: () => Promise.resolve(status),
  SetAccessMode: () => (refuse ? Promise.reject(refuse) : Promise.resolve()),
};
const App = new Proxy({}, { get: (_t, k) => own[k] || (() => Promise.resolve(null)) });
const t = writable((k) => k);
const api = { App, errText: (e) => e.message || String(e), copy: async () => true, openURL() {}, on: () => () => {} };
const stubs = {
  '../api.js': api,
  '../i18n/index.js': { t, locale: writable('system'), lang: writable('en'), LANGUAGES: [] },
  '../stores/nav.js': { focus: writable('bootstrap'), view: writable('settings') },
  '../features.js': feat,
  '../stores/dialog.js': { ask: async () => true },
  '../format.js': { short: (s) => s, when: () => '' },
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});

const { default: Settings } = await import('../src/lib/views/Settings.svelte');
const { default: AccessCard } = await import('../src/lib/components/AccessCard.svelte');

const settle = async () => { for (let i = 0; i < 60; i++) await Promise.resolve(); flush(); };
const words = (n, out = []) => { if (n.nodeType === 3) out.push(n.data); else n.childNodes.forEach((c) => words(c, out)); return out; };
const has = (n, s) => words(n).join('').includes(s);
const cards = (target) => all(target, (e) => /AccessCard\.svelte$/.test(e.attrs['data-spy'] || '')).length;
const proxySrc = readFileSync(new URL('../src/lib/views/Proxy.svelte', import.meta.url), 'utf8');
// the VPN page is drawn only while the VPN is shown (viewAllowed), and holds the card under the same flag
const onProxy = (f) => (feat.viewAllowed('proxy', f) && /\{#if \$features\.vpn\}\s*<AccessCard \{contacts\} \/>/.test(proxySrc) ? 1 : 0);

beforeEach(() => {
  refuse = null;
  status = { mode: 'public', link: '', webLink: '', joined: [], network: 'echofog-v2' };
  feat.features.set({ vpn: false, wallet: false, funds: false });
});
afterEach(() => unmountAll());

for (const vpn of [false, true]) {
  test(`with the VPN ${vpn ? 'shown' : 'hidden'} the card of the invitations is there exactly once`, async () => {
    const f = { vpn, wallet: false, funds: false };
    feat.features.set(f);
    const { target } = mount(Settings);
    await settle();
    assert.equal(cards(target), vpn ? 0 : 1, 'in the settings');
    assert.equal(cards(target) + onProxy(f), 1, 'in the whole window');
  });
}

const radio = (target, label) => all(target, (e) => e.tagName === 'BUTTON' && e.attrs.role === 'radio' && has(e, label))[0];
const afterSwitch = (target) => {
  const group = all(target, (e) => e.attrs.role === 'radiogroup')[0];
  const siblings = group.parentNode.childNodes.filter((n) => n.nodeType === 1);
  return siblings[siblings.indexOf(group) + 1];
};

test('without a listen address the reason stands beside the switch and stays', async () => {
  refuse = NO_LISTEN;
  const { target } = mount(AccessCard);
  await settle();
  radio(target, 'access.mode.hidden').handlers.click[0]({});
  await settle();
  assert.ok(has(afterSwitch(target), 'access.noListen'), 'the reason is right under the switch');
  clock.advance(10000); // the card asks for its status again
  await settle();
  assert.ok(has(afterSwitch(target), 'access.noListen'), 'a refresh does not take the reason away');
  refuse = null;
  radio(target, 'access.mode.hidden').handlers.click[0]({});
  await settle();
  assert.ok(!has(target, 'access.noListen'), 'gone once the mode is taken');
});

test('the words of a refusal are not what names it', async () => {
  refuse = 'Скрытый режим требует адреса для приглашений в настройках сети';
  const { target } = mount(AccessCard);
  await settle();
  radio(target, 'access.mode.hidden').handlers.click[0]({});
  await settle();
  assert.ok(has(afterSwitch(target), refuse) && !has(target, 'access.noListen'));
});

test('another refusal of the mode is shown there as the core words it', async () => {
  refuse = 'Не удалось перезапустить сеть в новом режиме доступа';
  const { target } = mount(AccessCard);
  await settle();
  radio(target, 'access.mode.hidden').handlers.click[0]({});
  await settle();
  assert.ok(has(afterSwitch(target), refuse));
});

test('while the VPN is hidden the card says nothing of sharing or a price', async () => {
  const { target } = mount(AccessCard);
  await settle();
  assert.ok(has(target, 'access.hintNoVpn') && has(target, 'access.mode.publicTextNoVpn'));
  feat.features.set({ vpn: true, wallet: false, funds: false });
  await settle();
  assert.ok(!has(target, 'NoVpn'));
});

test('the new texts exist in both languages and name no sharing', () => {
  for (const lang of ['en', 'ru']) {
    for (const k of ['access.noListen', 'access.hintNoVpn', 'access.mode.publicTextNoVpn', 'access.mode.hiddenTextNoVpn']) {
      assert.ok(texts[lang][k], `${lang} ${k}`);
      if (k !== 'access.noListen') assert.doesNotMatch(texts[lang][k], /раздач|раздаё|цен|shar|price/i, `${lang} ${k}`);
    }
  }
});

// FIRSTRUN-ACCESS-MODE: the welcome screen is refused the same way, and words the code too
test('the welcome screen words the refusal of the hidden mode', () => {
  const auth = readFileSync(new URL('../src/lib/views/Auth.svelte', import.meta.url), 'utf8');
  assert.match(auth, /'access-no-listen'[^\n]*\$t\('access\.noListen'\)/);
});
