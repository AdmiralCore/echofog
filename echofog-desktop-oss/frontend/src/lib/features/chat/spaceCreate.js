// SPACE-CREATE-1: a new space has no "group or channel" type. It is always private, and the card
// only picks the structure it starts with: ordinary channels and ordinary rights, changed later in
// the space's settings. The main channel (general) exists in every space already, so a template
// only lists what is added to it.
import { PERM } from '../../perms.js';

export const DEFAULT_TEMPLATE = 'community';

const WRITER = PERM.send | PERM.media | PERM.links | PERM.threads | PERM.react;

export const SPACE_TEMPLATES = {
  // just the main channel
  empty: { channels: [] },
  // a place to talk: announcements and a voice room beside the main channel
  community: {
    channels: [
      { nameKey: 'chats.space.channel.announcements', readOnly: true },
      { nameKey: 'chats.space.channel.lounge', voice: true },
    ],
  },
  // a place to broadcast: admins post announcements, everybody talks in the discussion. The role is
  // chosen in the invitation form (on the creator's device the form opens on this template's role),
  // so an invitation can let people in as subscribers (read-only by default), and the discussion
  // lets that role write.
  broadcast: {
    channels: [
      { nameKey: 'chats.space.channel.announcements', readOnly: true, broadcast: true },
      { nameKey: 'chats.space.channel.discussion', overrides: [{ role: 'subscriber', allow: WRITER }] },
    ],
    inviteRole: 'subscriber',
  },
};

const templateOf = (id) => SPACE_TEMPLATES[id] || SPACE_TEMPLATES[DEFAULT_TEMPLATE];

/** Whether the create button is on: a space needs a name and nothing else. */
export const canCreate = (name) => !!String(name || '').trim();

/** The channels a template adds to the main one, as ChatChannelSave takes them. */
export function spaceChannelSpecs(template, nameOf = (key) => key) {
  return templateOf(template).channels.map((c) => ({
    id: '',
    name: nameOf(c.nameKey),
    voice: !!c.voice,
    topic: '',
    readOnly: !!c.readOnly || !!c.broadcast,
    broadcast: !!c.broadcast,
    position: 0,
    parent: '',
    category: false,
    slowSecs: 0,
    open: '',
    overrides: (c.overrides || []).map((o) => ({ ...o })),
  }));
}

/**
 * The role an invitation made from this template starts with on this device ('' — the core's
 * default member role). The core has no place for a group-wide default, so it is not a setting of
 * the space: another admin's form opens on the core's default.
 */
export const inviteRoleFor = (template) => templateOf(template).inviteRole || '';

const inviteKey = (groupId) => 'echofog.inviteRole.' + groupId;

/** Remembers, on this device, which role the invitation form of this space opens on. */
export function rememberInviteRole(groupId, role) {
  try {
    if (role) localStorage.setItem(inviteKey(groupId), role);
    else localStorage.removeItem(inviteKey(groupId));
  } catch (_) { /* private mode: the form falls back to the default one */ }
}

/** The role this device's invitation form for this space opens on ('' — the core's default). */
export function defaultInviteRole(groupId) {
  try {
    return localStorage.getItem(inviteKey(groupId)) || '';
  } catch (_) {
    return '';
  }
}

/**
 * Creates a private space and the channels of its starting structure. The core still takes a kind
 * (CreateGroup: private / channel / open) for the spaces made before this window; here it is always
 * 'private'. Returns the core's group.
 */
export async function createSpace(app, { name, about = '', template = DEFAULT_TEMPLATE, nameOf } = {}) {
  const title = String(name || '').trim();
  if (!title) throw new Error('a space needs a name');
  const g = await app.CreateGroup(title, String(about || '').trim(), 'private');
  const ref = { kind: 'group', id: g.id };
  for (const spec of spaceChannelSpecs(template, nameOf)) await app.ChatChannelSave(ref, spec);
  rememberInviteRole(g.id, inviteRoleFor(template));
  return g;
}
