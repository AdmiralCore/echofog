import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { installDom, fakeClock, mount, unmountAll, all, flush } from './ui-harness.mjs';
import { moduleOf, Slot } from './hide-stubs.mjs';

// UI-HIDE-1, the safety rule: a kill switch that still holds the computer's traffic shows its banner with the button
// before the login, whatever the flags say. A person without a network must never be left without the button.

installDom();
fakeClock();

const { writable } = await import('./svelte-store-stub.mjs');
const feat = await import('../src/lib/features.js');
let held = true;
let released = 0;
const App = new Proxy({
  KillSwitchHeld: async () => held,
  ReleaseKillSwitch: async () => { released++; held = false; },
  GetRememberedUnlock: async () => ({ supported: false, enabled: false }),
}, { get: (t, k) => t[k] || (async () => null) });
const stubs = {
  '../api.js': { App },
  '../stores/session.js': { screen: writable('login'), profiles: writable(['p']), profile: writable('p'), recoveryPhrase: writable(''), unlockNote: writable(''), errText: (e) => String(e) },
  '../stores/theme.js': { resolvedTheme: writable('light'), toggleTheme() {} },
  '../motion.js': { stairs: () => ({}), shakeOn: () => ({}) },
  '../i18n/index.js': { t: writable((k) => k), lang: writable('ru'), locale: writable('ru'), LANGUAGES: [] },
  '../features.js': feat,
  '../components/ui/Button.svelte': { default: Slot },
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});
const { default: Auth } = await import('../src/lib/views/Auth.svelte');

const settle = async () => { for (let i = 0; i < 10; i++) await Promise.resolve(); flush(); };
const texts = (n, out = []) => { if (n.nodeType === 3) out.push(n.data); else n.childNodes.forEach((c) => texts(c, out)); return out; };
const has = (t, s) => texts(t).some((x) => x.includes(s));

beforeEach(() => { held = true; released = 0; });
afterEach(() => unmountAll());

for (const flags of [{ vpn: false, wallet: false, funds: false }, { vpn: true, wallet: true, funds: false }]) {
  test(`held kill switch: the banner is on the login screen with flags ${JSON.stringify(flags)}`, async () => {
    feat.features.set(flags);
    const { target } = mount(Auth);
    await settle();
    assert.ok(has(target, 'proxy.killHeld'), 'the banner');
    assert.ok(has(target, 'proxy.killUnblock'), 'its button');
  });
}

test('no held kill switch: no banner', async () => {
  held = false;
  const { target } = mount(Auth);
  await settle();
  assert.ok(!has(target, 'proxy.killHeld'));
});
