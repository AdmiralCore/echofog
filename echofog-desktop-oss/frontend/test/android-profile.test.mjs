import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { register } from 'node:module';

register('./hooks.mjs', import.meta.url);
const kept = new Map();
globalThis.localStorage = {
  getItem: (k) => (kept.has(k) ? kept.get(k) : null),
  setItem: (k, v) => kept.set(k, String(v)),
  removeItem: (k) => kept.delete(k),
};

// 863: the profile card and the privacy section on the phone.
const p = await import('../src/lib/ownprofile.js');
const { NOT_ON_PHONE } = await import('../src/lib/platform.js');
const src = (f) => readFileSync(new URL('../src/lib/' + f, import.meta.url), 'utf8');

const mobile = new URL('../../../echofog-core-oss/mobile/', import.meta.url);
const phoneNames = new Set(readdirSync(mobile).filter((f) => f.endsWith('.go') && !f.endsWith('_test.go'))
  .flatMap((f) => [...readFileSync(new URL(f, mobile), 'utf8').matchAll(/^\t\t"([A-Z]\w*)":/gm)].map((m) => m[1])));

// what the cards call that the phone lacks, and the gate that keeps it away
const gated = { GetPrivacy: 'whoWrites', SetPrivacy: 'whoWrites', Logout: 'signOut' };

const called = (text) => [...text.matchAll(/\bApp\.([A-Z]\w*)\(/g)].map((m) => m[1]);

test('what the profile card and the privacy section call is on the phone, or behind a gate', () => {
  const settings = src('views/Settings.svelte');
  const names = new Set([...called(src('components/PrivacyCard.svelte')), ...called(src('ownprofile.js')), 'AddContactFromSpace']);
  assert.match(settings, /on:click=\{signOut\}/);
  names.add('Logout'); // the card's sign-out button
  assert.ok(names.has('SetOwnProfile') && names.has('GetBlockedPeers'), [...names].join());
  const missing = [...names].filter((n) => !phoneNames.has(n) && !gated[n]);
  assert.deepEqual(missing, []);
  for (const gate of new Set(Object.values(gated))) assert.ok(NOT_ON_PHONE.includes(gate), gate);
  assert.match(settings, /\{#if offers\('signOut'\)\}\s*<Button icon="logout" on:click=\{signOut\}>/);
  assert.match(src('components/PrivacyCard.svelte'), /offers\('whoWrites'\)/);
});

test('the phone shows the blocked list and the spaces setting without the settings it lacks', () => {
  const card = src('components/PrivacyCard.svelte');
  assert.match(card, /onMount\(\(\) => \{\s*load\(\);\s*loadReceipts\(\);/);
  assert.match(card, /if \(whoWrites\) privacy = await App\.GetPrivacy\(\);\s*blocked = /);
  assert.match(card, /\{#if loaded\}/);
});

const JPEG = [0xff, 0xd8, 0xff, 0xe0, 1, 2, 3, 4, 5, 6, 7, 8, 9];
const host = (answer) => ({ pickAvatar: async () => answer });

test('a picture the host picked goes through the same check and shrink as on the desktop', async () => {
  let given;
  const shrink = async (file, size, max) => { given = [[...new Uint8Array(await file.arrayBuffer())], size, max]; return 'small'; };
  assert.equal(await p.avatarFromHost(host({ data: Buffer.from(JPEG).toString('base64') }), shrink), 'small');
  assert.deepEqual(given, [JPEG, 96, p.AVATAR_MAX]);
  assert.equal(await p.avatarFromHost(host({ cancelled: true }), shrink), null);
  await assert.rejects(p.avatarFromHost(host({ error: 'badType' }), shrink), { message: 'settings.avatar.badType' });
  await assert.rejects(p.avatarFromHost(host({ error: 'tooBig' }), shrink), { message: 'settings.avatar.tooLarge' });
  await assert.rejects(p.avatarFromHost(host({ error: 'something else' }), shrink), { message: 'settings.avatar.unreadable' });
});

test('the phone picks the picture through the host, not through a file field', () => {
  assert.match(src('views/Settings.svelte'), /__efandroid[\s\S]*avatarFromHost\(/);
  assert.match(src('android/bridge.js'), /pickAvatar: \(\) => ask\('avatar\.pick'\)/);
});

test('a name the core did not take is said in the log, and tried again when the network is back', async () => {
  let calls = 0;
  let up = false;
  const App = { SetOwnProfile: async () => { calls++; if (!up) throw new Error('not ready'); } };
  const said = [];
  kept.set('echofog.displayName.alice', 'Аня');
  const pub = p.publisher(App, () => 'alice', 3, (m) => said.push(m));
  for (let i = 0; i < 6; i++) await pub.tick(true);
  assert.equal(calls, 3);
  assert.equal(said.length, 1);
  assert.ok(!said[0].includes('Аня'));
  await pub.tick(false);
  assert.equal(calls, 3);
  up = true;
  await pub.tick(true);
  await pub.tick(true);
  assert.equal(calls, 4);
  assert.equal(said.length, 1);
  assert.match(src('views/Shell.svelte'), /ownProfile\.tick\(/);
});

// on 360 px a title of its own beside a labelled switch is squeezed into one word a line
test('the spaces setting is one switch with its title and hint, and no second title beside it', () => {
  const card = src('components/PrivacyCard.svelte');
  assert.match(card, /<Toggle label=\{\$t\('settings\.allowFromSpaces'\)\} hint=\{\$t\('settings\.allowFromSpacesHint'\)\}/);
  assert.doesNotMatch(card, /<p>\{\$t\('settings\.allowFromSpaces'\)\}<\/p>/);
});
