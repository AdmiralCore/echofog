import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// PROFILE-WIRE-1: the name and the picture of the account reach the core (at the start and on a save), and the
// screens show what the others published (docs/protocol/v2/member-profile.md: JPEG or WebP, at most 16 KiB).

const kept = new Map();
globalThis.localStorage = {
  getItem: (k) => (kept.has(k) ? kept.get(k) : null),
  setItem: (k, v) => kept.set(k, String(v)),
  removeItem: (k) => kept.delete(k),
};
const { displayName, useDisplayName } = await import('../src/lib/contact.js');
const { forgetLocalTraces } = await import('../src/lib/traces.js');
const p = await import('../src/lib/ownprofile.js');

const JPEG = [0xff, 0xd8, 0xff, 0xe0, 0, 0, 0, 0, 0, 0, 0, 0];
const PNG = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0];
const WEBP = [0x52, 0x49, 0x46, 0x46, 1, 2, 3, 4, 0x57, 0x45, 0x42, 0x50];
const file = (bytes) => new Blob([new Uint8Array(bytes)]);
const b64 = (bytes) => Buffer.from(bytes).toString('base64');

test('a picture is told by its first bytes, not by its name', () => {
  assert.equal(p.pictureKind(new Uint8Array(JPEG)), 'jpeg');
  assert.equal(p.pictureKind(new Uint8Array(PNG)), 'png');
  assert.equal(p.pictureKind(new Uint8Array(WEBP)), 'webp');
  assert.equal(p.pictureKind(new Uint8Array([0x47, 0x49, 0x46, 0x38])), '', 'a GIF is not taken');
});

test('a picked picture is shrunk to the limit of the record, with a readable reason when it is not', async () => {
  const asked = [];
  const ok = await p.pickAvatar(file(PNG), async (...a) => { asked.push(a.slice(1)); return b64(JPEG); });
  assert.equal(ok, b64(JPEG));
  assert.deepEqual(asked, [[96, p.AVATAR_MAX]], '96 px square, at most 16 KiB');
  await assert.rejects(p.pickAvatar(file([1, 2, 3, 4]), async () => b64(JPEG)), { message: 'settings.avatar.badType' });
  await assert.rejects(p.pickAvatar(file(JPEG), async () => { throw new Error('the picture stays too large'); }), { message: 'settings.avatar.tooBig' });
  await assert.rejects(p.pickAvatar(file(JPEG), async () => { throw new Error('decode failed'); }), { message: 'settings.avatar.unreadable' });
});

const recorder = () => {
  const sent = [];
  return { sent, App: { SetOwnProfile: async (...a) => sent.push(a) } };
};

test('the core gets the name and the picture of this profile', async () => {
  kept.clear();
  const { sent, App } = recorder();
  useDisplayName('alice');
  displayName.set('  Аня  ');
  p.saveAvatar('alice', b64(JPEG));
  await p.publishProfile(App, 'alice');
  assert.deepEqual(sent, [['Аня', b64(JPEG)]]);
  assert.equal(p.profileName('я'.repeat(80)).length, 64, 'the name fits the record');
});

test('the name typed in one profile is neither shown nor published by another', async () => {
  kept.clear();
  kept.set('echofog.displayName', 'Старое общее');
  const { sent, App } = recorder();
  useDisplayName('work');
  displayName.set('Иван Петров');
  useDisplayName('anon');
  let shown;
  displayName.subscribe((v) => { shown = v; })();
  assert.equal(shown, '', 'the other profile does not see it');
  await p.publishProfile(App, 'anon');
  assert.deepEqual(sent, []);
  await p.publishProfile(App, 'work');
  assert.deepEqual(sent, [['Иван Петров', '']]);
  useDisplayName('work');
  displayName.subscribe((v) => { shown = v; })();
  assert.equal(shown, 'Иван Петров', 'its own profile keeps it');
});

test('without a name set by the person nothing is handed over: not the profile name, not an empty one', async () => {
  kept.clear();
  const { sent, App } = recorder();
  useDisplayName('default');
  await p.publishProfile(App, 'default');
  p.saveAvatar('default', b64(JPEG));
  await p.publishProfile(App, 'default');
  assert.deepEqual(sent, []);
  displayName.set('Аня');
  displayName.set('');
  await p.publishProfile(App, 'default');
  assert.deepEqual(sent, [['', b64(JPEG)]], 'a name the person took back is told to the core, which publishes nothing');
});

test('deleting a profile takes only its name and picture; the others stay and are not overwritten', async () => {
  kept.clear();
  const storage = {
    get length() { return kept.size; },
    key: (i) => [...kept.keys()][i] ?? null,
    removeItem: (k) => kept.delete(k),
  };
  const { sent, App } = recorder();
  for (const [who, name] of [['work', 'Иван'], ['anon', 'Тень']]) {
    useDisplayName(who);
    displayName.set(name);
    p.saveAvatar(who, b64(JPEG));
  }
  useDisplayName('');
  kept.set('echofog.feed', 'x');
  forgetLocalTraces(storage, 'work');
  assert.deepEqual([...kept.keys()].sort(), ['echofog.avatar.anon', 'echofog.displayName.anon']);
  await p.publishProfile(App, 'anon');
  assert.deepEqual(sent, [['Тень', b64(JPEG)]]);
  kept.clear(); // the storage of the window was cleared: the core keeps what it has
  await p.publishProfile(App, 'anon');
  assert.equal(sent.length, 1);
});

test('at the start the profile is handed over until the core takes it, then never again', async () => {
  let calls = 0;
  const App = { SetOwnProfile: async () => { calls++; if (calls < 3) throw new Error('not ready'); } };
  kept.set('echofog.displayName.alice', 'Аня');
  const pub = p.publisher(App, () => 'alice');
  for (let i = 0; i < 6; i++) await pub.tick();
  assert.equal(calls, 3);
});

test('a member is named by my own alias, else by the name published in the space, else by the id', () => {
  const short = (id) => id.slice(0, 4);
  assert.equal(p.memberName({ peerId: 'abcdef', name: 'Вера' }, 'Моя Вера', short), 'Моя Вера');
  assert.equal(p.memberName({ peerId: 'abcdef', name: 'Вера' }, '', short), 'Вера');
  assert.equal(p.memberName({ peerId: 'abcdef' }, '', short), 'abcd');
});

const src = (f) => readFileSync(new URL('../src/lib/' + f, import.meta.url), 'utf8');

test('the screens show the published name and picture, and the actions are there', () => {
  for (const f of ['features/chat/MembersPanel.svelte', 'features/chat/ChatInfo.svelte']) {
    assert.match(src(f), /memberName\(/, f + ' names the member');
    assert.match(src(f), /src=\{m\.avatar/, f + ' shows the picture');
  }
  assert.match(src('features/chat/ChatInfo.svelte'), /m\.canAddContact[\s\S]*AddContactFromSpace\(conv\.groupId, m\.peerId\)|AddContactFromSpace\(conv\.groupId, m\.peerId\)[\s\S]*m\.canAddContact/);
  const req = src('features/chat/GroupRequests.svelte');
  assert.match(req, /memberName\(r,/);
  assert.match(req, /src=\{r\.avatar/);
  const priv = src('components/PrivacyCard.svelte');
  assert.match(priv, /AllowContactFromSpaces\(\)/);
  assert.match(priv, /SetAllowContactFromSpaces\(/);
  assert.match(src('views/Settings.svelte'), /publishProfile\(App/);
  assert.match(src('views/Settings.svelte'), /pickAvatar\(/);
  assert.match(src('views/Shell.svelte'), /publisher\(App/);
  assert.match(src('views/Shell.svelte'), /useDisplayName\(\$profile\)/);
});

test('the desktop app binds the four calls to the frontend (Go, Wails bindings)', () => {
  const go = readFileSync(new URL('../../app_spaces.go', import.meta.url), 'utf8');
  const js = readFileSync(new URL('../wailsjs/go/main/App.js', import.meta.url), 'utf8');
  for (const name of ['SetOwnProfile', 'AllowContactFromSpaces', 'SetAllowContactFromSpaces', 'AddContactFromSpace']) {
    assert.ok(go.includes(`func (a *App) ${name}(`), name + ' in Go');
    assert.ok(js.includes(`export function ${name}(`), name + ' in App.js');
  }
});
