import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { installDom, fakeClock, mount, unmountAll, all, flush } from './ui-harness.mjs';
import { moduleOf, Slot } from './hide-stubs.mjs';

// A profile whose key file is damaged takes no password: the login screen offers its removal instead.

installDom();
fakeClock();

const { writable } = await import('./svelte-store-stub.mjs');
let damaged = true;
const App = new Proxy({
  ProfileKeyDamaged: async (name) => damaged && name === 'p',
  KillSwitchHeld: async () => false,
  GetRememberedUnlock: async () => ({ supported: false, enabled: false }),
}, { get: (t, k) => t[k] || (async () => null) });
const REMOVAL = '../components/DamagedProfile.svelte';
const stubs = {
  '../api.js': { App },
  '../stores/session.js': { screen: writable('login'), profiles: writable(['p']), profile: writable('p'), recoveryPhrase: writable(''), unlockNote: writable(''), errText: (e) => String(e) },
  '../stores/theme.js': { resolvedTheme: writable('light'), toggleTheme() {} },
  '../motion.js': { stairs: () => ({}), shakeOn: () => ({}) },
  '../i18n/index.js': { t: writable((k) => k), lang: writable('ru'), locale: writable('ru'), LANGUAGES: [] },
  '../features.js': await import('../src/lib/features.js'),
  '../components/ui/Button.svelte': { default: Slot },
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});
const { default: Auth } = await import('../src/lib/views/Auth.svelte');

const settle = async () => { for (let i = 0; i < 10; i++) await Promise.resolve(); flush(); };
const texts = (n, out = []) => { if (n.nodeType === 3) out.push(n.data); else n.childNodes.forEach((c) => texts(c, out)); return out; };
const spies = (t, spec) => all(t, (e) => e.getAttribute('data-spy') === spec);

afterEach(() => unmountAll());

test('a damaged key file: the removal is offered on the login screen, no password is asked', async () => {
  damaged = true;
  const { target } = mount(Auth);
  await settle();
  assert.equal(spies(target, REMOVAL).length, 1);
  assert.equal(spies(target, '../components/ui/Input.svelte').length, 0);
});

test('a sound profile: the password is asked', async () => {
  damaged = false;
  const { target } = mount(Auth);
  await settle();
  assert.equal(spies(target, REMOVAL).length, 0);
  assert.equal(spies(target, '../components/ui/Input.svelte').length, 1);
});

test('the removal says what happened and what can be done', async () => {
  const { default: Removal } = await import('../src/lib/components/DamagedProfile.svelte');
  const { target } = mount(Removal, { name: 'p' });
  await settle();
  assert.ok(texts(target).some((x) => x.includes('auth.keyDamaged')));
});
