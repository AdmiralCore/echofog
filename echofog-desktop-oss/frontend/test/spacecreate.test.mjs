import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  DEFAULT_TEMPLATE, canCreate, createSpace, defaultInviteRole, inviteRoleFor,
} from '../src/lib/features/chat/spaceCreate.js';
import chats from '../src/lib/i18n/ns/chats.js';

// the space dialog is a component; the part that decides what to create is plain JS and is tested
// here against a fake core, the window itself by what its markup binds to.
const form = readFileSync(new URL('../src/lib/views/Chats.svelte', import.meta.url), 'utf8');
const invites = readFileSync(new URL('../src/lib/features/chat/GroupInvites.svelte', import.meta.url), 'utf8');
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
  assert.equal(ann.broadcast, true, 'announcements are a broadcast channel');
  assert.equal(talk.name, 'Discussion');
  assert.equal(talk.readOnly, false);
  assert.equal(talk.broadcast, false, 'the discussion is an ordinary one');
  assert.ok(talk.overrides.some((o) => o.role === 'subscriber' && (o.allow & 1)), 'subscribers may write in the discussion');
  assert.equal(inviteRoleFor('broadcast'), 'subscriber');
  assert.equal(inviteRoleFor('community'), '');
  assert.equal(defaultInviteRole('g1'), 'subscriber', 'the invite form opens on the subscriber role');
});

// p.1 of the acceptance: the quick link of any space lets people in as members. The core's
// GetGroupInvite sends Role "", so the link cannot carry a role (GroupQuickLink takes only that);
// without touching the core the honest minimum is to say so and offer the invitation with a role.
test('the quick link says it lets people in as members and offers an invitation with a role', () => {
  for (const lang of ['en', 'ru']) {
    const text = chats[lang]['chats.inv.quickHint'];
    assert.match(text, /member|участник/i, `${lang}: the quick link names the role it gives`);
    assert.doesNotMatch(text, /subscriber|подписчик/i, `${lang}: the quick link promises no subscriber role`);
  }
  // the hint has to be printed by the block, not merely mentioned in the file
  assert.match(invites, /\$t\([^}]*'chats\.inv\.quickHint'[^}]*\)/, 'the quick block prints the hint');
  assert.match(invites, /\$t\('chats\.inv\.withRole'\)/, 'the invitation with a role stands beside the link');
  // p.2 of the acceptance: the role is given in the invitation form, whose role pills a member
  // without the right to manage roles does not get. So the button that promises a role is offered
  // only where roles can be given; a plain invitation stays for others.
  const withRole = invites.match(/\{#if ([^}]*)\}\s*<button[^>]*on:click=\{startInvite\}[^>]*>\s*\{\$t\('chats\.inv\.withRole'\)\}/);
  assert.ok(withRole, 'the invitation with a role sits behind a condition of its own');
  assert.match(withRole[1], /givable\.length/,
    'a member without the right to give roles is not offered an invitation with one');
  assert.match(invites, /\$t\('chats\.inv\.new'\)/, 'the plain invitation is still made from the panel');
  const start = invites.match(/function startInvite\(\) \{[\s\S]*?\n  \}/);
  assert.ok(start, 'one function opens the invitation form');
  assert.match(start[0], /role: defaultInviteRole\(conv\.groupId\)/, 'the form starts on the role of this space');
});

// p.3 of the acceptance: the role of a template is a preference of this device, not a setting of
// the space. The card says what a newcomer really gets and where the subscriber role is chosen.
test('the broadcast card tells the truth about the role newcomers get', () => {
  for (const lang of ['en', 'ru']) {
    const text = chats[lang]['chats.space.inviteRole'];
    assert.match(text, /member|участник/i, `${lang}: a newcomer is a member`);
    assert.match(text, /invitation|приглашени/i, `${lang}: the invitation is where the role is chosen`);
    assert.match(text, /subscriber|подписчик/i, `${lang}: the subscriber role is named`);
  }
  assert.match(form, /chats\.space\.inviteRole/, 'the broadcast card shows it');
  assert.equal(defaultInviteRole('another-space'), '', 'another device starts at the core default');
});

// p.4 of the acceptance: the switch "Group / Channel" is gone, so its two hints are dead keys.
test('the type hints of the old Group / Channel switch are gone', () => {
  for (const lang of ['en', 'ru']) {
    assert.equal(chats[lang]['chats.groupHint'], undefined, `${lang}: chats.groupHint is unused`);
    assert.equal(chats[lang]['chats.channelHint'], undefined, `${lang}: chats.channelHint is unused`);
  }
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
