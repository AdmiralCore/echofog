import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { installDom, fakeClock, mount, unmountAll, all, flush, spyComponent } from './ui-harness.mjs';
import { moduleOf, Slot } from './hide-stubs.mjs';

// UI-HIDE-1: the real Shell on a fake DOM. With the flags off the rail has no VPN and no wallet, the keys Ctrl+2/3 open
// nothing, a stale view of a hidden section draws nothing; with the flags on all is as before.

installDom();
fakeClock();
const keys = {};
globalThis.window.addEventListener = (ev, fn) => { (keys[ev] ||= []).push(fn); };
globalThis.window.innerWidth = 1200;
globalThis.localStorage = { getItem: () => null, setItem() {} };
globalThis.requestAnimationFrame = (f) => setTimeout(f, 16);

const { writable } = await import('./svelte-store-stub.mjs');
const feat = await import('../src/lib/features.js');
const entrywait = await import('../src/lib/entrywait.js');
const view = writable('chats');
const chats = writable([]);
const App = new Proxy({}, { get: () => () => Promise.resolve(null) });
const t = writable((k) => k);
const stubs = {
  '../api.js': { App, openURL() {}, on: () => () => {} },
  '../stores/nav.js': { view, focus: writable('') },
  // the shared selector (SPACE-DELETED-1) is the same list here: no chat in this test is deleted
  '../stores/chats.js': { chats, listedChats: chats, activeId: writable('') },
  '../stores/session.js': { profile: writable('p') },
  '../stores/panels.js': { selfCards: writable({}), railCardShown: () => false },
  '../stores/call.store.js': { isCallActive: writable(false), initCallEvents() {} },
  '../stores/lan.js': { lan: writable({ state: 'off', outside: 0 }), startLan: () => () => {}, lanBanner: () => false },
  '../stores/net.js': { netStatus: writable({}), netState: () => 'offline', netText: () => '' },
  '../stores/theme.js': { resolvedTheme: writable('light'), toggleTheme() {} },
  '../stores/anon.js': { anon: writable(null), refreshAnon() {} },
  '../errscreen.js': { errorScreen: writable(null), notice: writable(null), noticeKey: () => '' },
  '../motion.js': { reduced: writable(false) },
  '../i18n/index.js': { t },
  '../contact.js': { displayName: writable('') },
  '../soundsBind.js': { bindSounds: () => () => {} },
  '../stores/soundreact.js': { bindReactionSounds: () => () => {} },
  '../links.js': { openLinkDialog() {}, looksLikeLink: () => false },
  '../stores/peers.store.js': { loadPeerDirectory() {} },
  '../features.js': feat,
  '../entrywait.js': entrywait,
  '../components/ui/Tooltip.svelte': { default: Slot },
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});

const { default: Shell } = await import('../src/lib/views/Shell.svelte');
const settle = async () => { for (let i = 0; i < 8; i++) await Promise.resolve(); flush(); };
const labels = (target) => all(target, (e) => e.tagName === 'BUTTON' && e.attrs['aria-label']).map((e) => e.attrs['aria-label']);
const press = (key) => { for (const fn of keys.keydown || []) fn({ ctrlKey: true, metaKey: false, altKey: false, shiftKey: false, key, preventDefault() {} }); };

beforeEach(() => { view.set('chats'); });
afterEach(() => { unmountAll(); keys.keydown = []; });

test('flags off: no VPN or wallet item in the rail', async () => {
  feat.features.set({ vpn: false, wallet: false, funds: false });
  const { target } = mount(Shell);
  await settle();
  const l = labels(target);
  assert.ok(!l.includes('shell.proxy'), 'the VPN item is hidden');
  assert.ok(!l.includes('shell.wallet'), 'the wallet item is hidden');
});

test('flags off: Ctrl+2 and Ctrl+3 open nothing, Ctrl+, still opens the settings', async () => {
  feat.features.set({ vpn: false, wallet: false, funds: false });
  mount(Shell);
  await settle();
  press('2');
  let v; view.subscribe((x) => (v = x))();
  assert.equal(v, 'chats');
  press('3'); view.subscribe((x) => (v = x))();
  assert.equal(v, 'chats');
  press(','); view.subscribe((x) => (v = x))();
  assert.equal(v, 'settings');
});

test('flags off: a stale view of a hidden section draws no Proxy and no Wallet', async () => {
  feat.features.set({ vpn: false, wallet: false, funds: false });
  const { target } = mount(Shell);
  view.set('proxy');
  await settle();
  assert.equal(all(target, (e) => e.attrs['data-spy'] === './Proxy.svelte').length, 0);
  view.set('wallet');
  await settle();
  assert.equal(all(target, (e) => e.attrs['data-spy'] === './Wallet.svelte').length, 0);
});

test('flags on: the items, the keys and the views are as before', async () => {
  feat.features.set({ vpn: true, wallet: true, funds: false });
  const { target } = mount(Shell);
  await settle();
  const l = labels(target);
  assert.ok(l.includes('shell.proxy') && l.includes('shell.wallet'));
  press('2');
  let v; view.subscribe((x) => (v = x))();
  assert.equal(v, 'proxy');
  await settle();
  assert.equal(all(target, (e) => e.attrs['data-spy'] === './Proxy.svelte').length, 1);
  press('3'); view.subscribe((x) => (v = x))();
  assert.equal(v, 'wallet');
});

test('flags off but funds in the wallet: the wallet view still draws (from the settings), the rail item does not', async () => {
  feat.features.set({ vpn: false, wallet: false, funds: true });
  const { target } = mount(Shell);
  view.set('wallet');
  await settle();
  assert.ok(!labels(target).includes('shell.wallet'));
  assert.equal(all(target, (e) => e.attrs['data-spy'] === './Wallet.svelte').length, 1);
});
