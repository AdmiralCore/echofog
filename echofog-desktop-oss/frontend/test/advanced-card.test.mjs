import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { installDom, fakeClock, mount, unmountAll, all, flush } from './ui-harness.mjs';
import { moduleOf } from './hide-stubs.mjs';

// UI-HIDE-1: Settings > Advanced. The switch for the testers shows the hidden VPN and wallet; a wallet that holds funds
// is never hidden without a way to it: while it is hidden the item "Wallet (there are funds)" opens it.

installDom();
fakeClock();

const { writable } = await import('./svelte-store-stub.mjs');
const feat = await import('../src/lib/features.js');
const view = writable('settings');
const saved = [];
const App = { SetFeatures: async (f) => { saved.push(f); } };
const stubs = {
  '../api.js': { App },
  '../stores/nav.js': { view },
  '../i18n/index.js': { t: writable((k) => k) },
  '../features.js': feat,
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});
const { default: AdvancedCard } = await import('../src/lib/components/AdvancedCard.svelte');

const settle = async () => { for (let i = 0; i < 8; i++) await Promise.resolve(); flush(); };
const texts = (n, out = []) => { if (n.nodeType === 3) out.push(n.data); else n.childNodes.forEach((c) => texts(c, out)); return out; };
const has = (target, s) => texts(target).some((x) => x.includes(s));
const current = () => { let v; feat.features.subscribe((x) => (v = x))(); return v; };

beforeEach(() => { saved.length = 0; view.set('settings'); feat.features.set({ vpn: false, wallet: false, funds: false }); });
afterEach(() => unmountAll());

test('the card has its title and the tester switch, off by default', async () => {
  const { target } = mount(AdvancedCard);
  await settle();
  assert.ok(has(target, 'advanced.title'));
  assert.ok(has(target, 'advanced.experimental'));
  const box = all(target, (e) => e.tagName === 'INPUT' && e.attrs.type === 'checkbox')[0];
  assert.ok(box, 'a switch');
  assert.ok(!box.attrs.checked && box.checked !== true, 'off');
});

test('turning the switch on shows the VPN and the wallet, and the core is told', async () => {
  const { target } = mount(AdvancedCard);
  await settle();
  const box = all(target, (e) => e.tagName === 'INPUT' && e.attrs.type === 'checkbox')[0];
  box.handlers.change[0]({ currentTarget: { checked: true }, target: { checked: true } });
  await settle();
  assert.deepEqual(saved.at(-1), { vpn: true, wallet: true });
  assert.equal(current().vpn, true);
  assert.equal(current().wallet, true);
});

test('with funds in a hidden wallet the item to it is there and opens it', async () => {
  feat.features.set({ vpn: false, wallet: false, funds: true });
  const { target } = mount(AdvancedCard);
  await settle();
  assert.ok(has(target, 'advanced.walletFunds'));
  const btn = all(target, (e) => e.tagName === 'BUTTON' && texts(e).some((x) => x.includes('advanced.walletFunds')))[0];
  btn.handlers.click[0]({});
  let v; view.subscribe((x) => (v = x))();
  assert.equal(v, 'wallet');
});

test('without funds, or with the wallet shown, there is no such item', async () => {
  const { target, destroy } = mount(AdvancedCard);
  await settle();
  assert.ok(!has(target, 'advanced.walletFunds'));
  destroy();
  feat.features.set({ vpn: false, wallet: true, funds: true });
  const second = mount(AdvancedCard);
  await settle();
  assert.ok(!has(second.target, 'advanced.walletFunds'));
});
