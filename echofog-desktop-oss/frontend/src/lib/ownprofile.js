// The own profile in the spaces (docs/protocol/v2/member-profile.md): the name shown to people and a small
// picture. The window hands them to the core at the start and on a save; the core keeps the limit of one
// record per ten minutes and writes nothing when nothing changed.
import { writable } from 'svelte/store';
import { savedName } from './contact.js';
import { squarePicture } from './picture.js';
import { log, errAttrs } from './uilog.js';

export const AVATAR_MAX = 16 * 1024;
const NAME_MAX = 64;

/** The picture of the open profile as base64, '' for none (for the screens). */
export const ownAvatar = writable('');

/** 'jpeg', 'png' or 'webp' by the first bytes of a picture; '' for anything else. */
export function pictureKind(b) {
  const is = (at, sig) => sig.every((v, i) => b[at + i] === v);
  if (is(0, [0xff, 0xd8, 0xff])) return 'jpeg';
  if (is(0, [0x89, 0x50, 0x4e, 0x47])) return 'png';
  if (is(0, [0x52, 0x49, 0x46, 0x46]) && is(8, [0x57, 0x45, 0x42, 0x50])) return 'webp';
  return '';
}

/** The name as the record takes it: trimmed, at most 64 characters. */
export function profileName(shown) {
  return Array.from((shown || '').trim()).slice(0, NAME_MAX).join('').trim();
}

// the picture is kept per profile: one account never hands over the picture of another
const avatarKey = (profile) => 'echofog.avatar.' + profile;

export function loadAvatar(profile) {
  let v = '';
  try { v = localStorage.getItem(avatarKey(profile)) || ''; } catch (_) { /* private mode */ }
  ownAvatar.set(v);
  return v;
}

export function saveAvatar(profile, b64) {
  try { localStorage.setItem(avatarKey(profile), b64 || ''); } catch (_) { /* private mode */ }
  ownAvatar.set(b64 || '');
}

/** A picked file as the picture of the record: 96 px JPEG of at most 16 KiB, as base64. Throws an Error
 *  whose message is the i18n key of the reason. */
export async function pickAvatar(file, shrink = squarePicture) {
  const head = new Uint8Array(await file.slice(0, 12).arrayBuffer());
  if (!pictureKind(head)) throw new Error('settings.avatar.badType');
  try {
    return await shrink(file, 96, AVATAR_MAX);
  } catch (err) {
    throw new Error(/too large/.test(err?.message || '') ? 'settings.avatar.tooBig' : 'settings.avatar.unreadable');
  }
}

// the words of the phone's host for a file it did not hand over (AvatarPick.java)
const HOST_REFUSALS = { badType: 'settings.avatar.badType', tooBig: 'settings.avatar.tooLarge' };

/** A picture picked through the phone's host, which hands over its bytes and nothing else: base64 of the
 *  record's picture, made as pickAvatar makes it, or null when nothing was picked. */
export async function avatarFromHost(host, shrink = squarePicture) {
  const got = await host.pickAvatar();
  if (got?.cancelled) return null;
  if (!got?.data) throw new Error(HOST_REFUSALS[got?.error] || 'settings.avatar.unreadable');
  const bytes = Uint8Array.from(atob(got.data), (c) => c.charCodeAt(0));
  return pickAvatar(new Blob([bytes]), shrink);
}

/** Hands the saved name and picture of the profile to the core. Only a name the person set goes out: with
 *  nothing saved here (the name of the local profile never stands in) the core is not called and keeps what
 *  it has. */
export async function publishProfile(App, profile) {
  const name = savedName(profile);
  if (name === null) return;
  await App.SetOwnProfile(profileName(name), loadAvatar(profile));
}

/** Hands the profile over at the start: tick(online) again until the core takes it (its network part may
 *  not be up yet), at most `tries` times in a row. After the last one it says so in the log and begins anew
 *  when the network comes back. */
export function publisher(App, profileOf, tries = 24, report = (m, e) => log.warn('profile', m, errAttrs(e))) {
  let done = false;
  let busy = false;
  let left = tries;
  let was = false;
  return {
    async tick(online = true) {
      if (online && !was) left = tries;
      was = online;
      if (done || busy || left <= 0) return;
      const p = profileOf();
      if (!p) return;
      busy = true;
      left--;
      try {
        await publishProfile(App, p);
        done = true;
      } catch (err) {
        if (left === 0) report(`the name and the picture were not handed to the core in ${tries} tries; the next ones are when the network is back`, err);
      } finally {
        busy = false;
      }
    },
  };
}

/** Who a member is on the screen: my own alias for a contact, else the name they published, else the id. */
export function memberName(member, alias, short) {
  return alias || member.name || short(member.peerId);
}
