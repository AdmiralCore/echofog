import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { lanAvailable, lanMarkable, lanChecked, isNearby, nearKind, lanBanner } from '../src/lib/lan.js';
import lanNs from '../src/lib/i18n/ns/lan.js';

const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

const on = { mode: 'auto', state: 'on', locked: '', network: 'own', nearby: ['aa'.repeat(32)] };

test('the switch is off and unusable while anonymous mode locks it, whatever the saved mode says', () => {
  const locked = { mode: 'on', state: 'locked', locked: 'anonymous', nearby: [] };
  assert.equal(lanAvailable(locked), false);
  assert.equal(lanChecked(locked), false, 'a saved "on" does not show as on under the lock');
  assert.equal(lanAvailable({ mode: 'auto', state: 'unavailable', locked: '', nearby: [] }), false);
  assert.equal(lanChecked(on), true);
  assert.equal(lanChecked({ ...on, mode: 'off', state: 'off' }), false);
});

test('the switch is on only on a network marked as one\'s own, and cannot be flipped where none can be told', () => {
  assert.equal(lanChecked({ ...on, network: 'other', state: 'off' }), false);
  assert.equal(lanMarkable({ ...on, network: 'other', state: 'off' }), true);
  assert.equal(lanMarkable({ ...on, network: '', state: 'off' }), false);
  assert.equal(lanChecked({ ...on, mode: 'on', network: '' }), true);
});

test('a contact is nearby only when the core lists it; the status line tells connected from seen', () => {
  const id = 'aa'.repeat(32);
  assert.equal(isNearby(on, id), true);
  assert.equal(isNearby(on, id.toUpperCase()), true);
  assert.equal(isNearby(on, 'bb'.repeat(32)), false);
  assert.equal(isNearby(on, ''), false);
  // seen nearby is not connected over the network: the mark of the path comes from the path in use
  assert.equal(nearKind(on, id, true), '', 'connected another way: the ordinary status');
  assert.equal(nearKind({ ...on, overLan: [id] }, id.toUpperCase(), true), 'lan');
  assert.equal(nearKind(on, id, false), 'near');
  assert.equal(nearKind(on, 'bb'.repeat(32), true), '');
});

test('the banner needs the feature on, no connection out, and a short grace', () => {
  assert.equal(lanBanner({ ...on, outside: 0 }, 10000), true, 'a live session with a friend nearby, none outside: the banner shows');
  assert.equal(lanBanner({ ...on, outside: 0 }, 1000), false, 'a start is not an outage');
  assert.equal(lanBanner({ ...on, outside: 2 }, 10000), false, 'a session outside the network: the internet works');
  assert.equal(lanBanner({ ...on, state: 'locked', outside: 0 }, 10000), false, 'locked: nothing works nearby');
  assert.equal(lanBanner({ ...on, state: 'off', outside: 0 }, 10000), false);
});

test('every lan text exists in English and Russian, with the same keys and no leftovers', () => {
  const en = Object.keys(lanNs.en).sort();
  const ru = Object.keys(lanNs.ru).sort();
  assert.deepEqual(en, ru);
  for (const k of ru) assert.ok(lanNs.ru[k].trim(), k);
  assert.match(lanNs.ru['lan.title'], /Устройства в этой сети/);
});

test('the screens are wired: settings card, contact mark, status line, banner, QR from a file', () => {
  assert.match(read('views/Settings.svelte'), /LanCard/);
  assert.match(read('views/Settings.svelte'), /id: 'lan'/);
  assert.match(read('views/Chats.svelte'), /isNearby\(\$lan, c\.peerId\)/);
  assert.match(read('features/chat/ChatHeader.svelte'), /nearKind\(\$lan, conv\.peerId, conv\.online\)/);
  const shell = read('views/Shell.svelte');
  assert.match(shell, /lanBanner\(/);
  assert.match(shell, /startLan\(\)/);
  assert.match(read('views/Chats.svelte'), /lan\.qr\.file/);
});

test('the banner and the mark respect reduced motion: no motion of their own', () => {
  const shell = read('views/Shell.svelte');
  const banner = shell.slice(shell.indexOf('showLan'));
  assert.match(banner, /\$reduced \? 0/, 'the banner transition has zero duration when motion is reduced');
});

test('the strict lock has its own text, and the banner no longer reads the peer count', () => {
  assert.ok(lanNs.ru['lan.locked.strict'] && lanNs.en['lan.locked.strict']);
  assert.doesNotMatch(read('views/Shell.svelte'), /lanBanner\(\$lan, online/);
});

test('the core binding exists for the switch and its state', () => {
  const js = readFileSync(new URL('../wailsjs/go/main/App.js', import.meta.url), 'utf8');
  assert.match(js, /GetLANDiscovery/);
  assert.match(js, /SetLANDiscovery/);
  assert.match(js, /SetLANNetwork/);
});
