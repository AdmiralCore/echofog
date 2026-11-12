import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  DEFAULT_TEMPLATE, canCreate, createSpace, defaultInviteRole, inviteRoleFor,
} from '../src/lib/features/chat/spaceCreate.js';

// the space dialog is a component; the part that decides what to create is plain JS and is tested
// here against a fake core, the window itself by what its markup binds to.
const form = readFileSync(new URL('../src/lib/views/Chats.svelte', import.meta.url), 'utf8');
const labels = {
  'chats.space.channel.announcements': 'Announcements',
  'chats.space.channel.lounge': 'Lounge',
  'chats.space.channel.discussion': 'Discussion',
};
const nameOf = (key) => labels[key] || key;

// the invite form reads the role it opens on from the device
const store = new Map();
globalThis.localStorage = {
  getItem: (k) => (store.has(k) ? store.get(k) : null),
  setItem: (k, v) => store.set(k, String(v)),
  removeItem: (k) => store.delete(k),
};

function fakeApp() {
  const calls = { groups: [], channels: [] };
  return {
    calls,
    async CreateGroup(title, about, kind) {
      calls.groups.push({ title, about, kind });
      return { id: 'g1', title };
    },
    async ChatChannelSave(ref, spec) {
      calls.channels.push({ ref, spec });
      return { ...spec, id: 'c' + calls.channels.length };
    },
  };
}

// SPACE-CREATE-1: no type switch. A new space is private, and the chosen card is only a starting
// structure of ordinary channels: the main one (general) is always there.
test('creating without a type makes a private space with the template channels', async () => {
  assert.equal(DEFAULT_TEMPLATE, 'community', 'the community card is chosen from the start');

  const app = fakeApp();
  await createSpace(app, { name: '  Studio  ', about: '  notes ', nameOf });
  assert.deepEqual(app.calls.groups, [{ title: 'Studio', about: 'notes', kind: 'private' }]);
  assert.deepEqual(app.calls.channels.map((c) => c.spec.name), ['Announcements', 'Lounge']);
  assert.deepEqual(app.calls.channels[0].ref, { kind: 'group', id: 'g1' });
  assert.equal(app.calls.channels[0].spec.readOnly, true, 'announcements are for admins');
  assert.equal(app.calls.channels[1].spec.voice, true, 'the lounge is a voice room');

  const empty = fakeApp();
  await createSpace(empty, { name: 'Plain', template: 'empty', nameOf });
  assert.equal(empty.calls.groups[0].kind, 'private');
  assert.deepEqual(empty.calls.channels, [], 'the empty start adds no channel: the main one is there already');
});

// the broadcast card: announcements are written by admins only, the discussion is where everybody
// talks, and an invitation starts with the subscriber role.
test('the broadcast template keeps announcements admin-only and invites subscribers', async () => {
  const app = fakeApp();
  await createSpace(app, { name: 'News', template: 'broadcast', nameOf });
  const [ann, talk] = app.calls.channels.map((c) => c.spec);
  assert.equal(ann.name, 'Announcements');
  assert.equal(ann.readOnly, true, 'announcements: admins only');
  assert.equal(talk.name, 'Discussion');
  assert.equal(talk.readOnly, false);
  assert.ok(talk.overrides.some((o) => o.role === 'subscriber' && (o.allow & 1)), 'subscribers may write in the discussion');
  assert.equal(inviteRoleFor('broadcast'), 'subscriber');
  assert.equal(inviteRoleFor('community'), '');
  assert.equal(defaultInviteRole('g1'), 'subscriber', 'the invite form opens on the subscriber role');
});

test('the create form needs a name, takes Enter and closes on Esc', () => {
  assert.equal(canCreate('   '), false);
  assert.equal(canCreate(' Studio '), true);
  assert.match(form, /on:submit\|preventDefault=\{createSpace\}/, 'Enter in the form creates');
  assert.match(form, /disabled=\{busy \|\| !canCreate\(name\)\}/, 'Create is off while the name is empty');
  assert.match(form, /if \(e\.key === 'Escape'/, 'Esc closes the window');
  assert.match(form, /bind:this=\{nameInput\}/, 'the name field is the one focused');
  assert.match(form, /type="radio"/, 'the structure is a card radio');
  assert.doesNotMatch(form, /groupKind|chats\.channelHint/, 'the Group / Channel switch is gone');
});
