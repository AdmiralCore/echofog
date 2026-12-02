import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { mayOpenBans } from '../src/lib/rights.js';

// UI-POLISH-2b (acceptance F1, F2): the banned list is opened by the person's own right, not by somebody
// else's flag; the call's participant menu stays in the window and scrolls when the window is low.
const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const info = read('../src/lib/features/chat/ChatInfo.svelte');
const menu = read('../src/lib/components/call/ParticipantMenu.svelte');

test('the owner alone in a space can open the banned list (F1)', () => {
  const conv = { kind: 'group', myRole: 'owner', can: {} };
  const members = [{ peerId: 'me', role: 'owner', canBan: false }];
  assert.equal(mayOpenBans(conv, members), true);
});

test('a moderator who can manage the space can open it too, even with no other member flagged', () => {
  assert.equal(mayOpenBans({ kind: 'group', myRole: 'admin', can: { manage: true } }, []), true);
});

test('a plain member with nothing to ban does not open it; a member flagged canBan does', () => {
  assert.equal(mayOpenBans({ kind: 'group', myRole: 'member', can: {} }, [{ peerId: 'x', canBan: false }]), false);
  assert.equal(mayOpenBans({ kind: 'group', myRole: 'member', can: {} }, [{ peerId: 'x', canBan: true }]), true);
});

test('the panel asks with the person\'s own right, not only with the other members\' flags', () => {
  assert.match(info, /mayOpenBans\(conv, members\)/, 'the panel uses the own right');
  assert.doesNotMatch(info, /canListBans = group && mayListBans\(members\)/, 'the old rule is gone');
});

test('the participant menu is measured at its size and stays in the window, scrolling when low (F2)', () => {
  assert.match(menu, /offsetWidth/, 'layout size, not the scaled one');
  assert.match(menu, /offsetHeight/);
  assert.match(menu, /placeAt\(/);
  assert.match(menu, /max-height:\{?maxH|maxHeight/, 'the menu gets a height limit');
  assert.match(menu, /overflow-y:\s*auto/, 'and scrolls within it');
});
