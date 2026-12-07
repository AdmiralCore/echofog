import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { LINK_SCHEME, codeText, deviceRows, looksLikeInvitation } from '../src/lib/devices.js';

// MULTIDEVICE-2B3: Settings → Devices.
const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('only text that starts like an invitation is sent to the core', () => {
  assert.equal(looksLikeInvitation(' ' + LINK_SCHEME + '?d=x'), true);
  assert.equal(looksLikeInvitation('hello'), false);
  assert.equal(looksLikeInvitation(null), false);
});

test('six digits are read in two groups', () => {
  assert.equal(codeText('482913'), '482 913');
  assert.equal(codeText('482 913'), '482 913');
  assert.equal(codeText(''), '');
});

test('this device comes first, then the one that writes, then the others in order of arrival', () => {
  const rows = deviceRows([
    { label: 'old', added: 1 },
    { label: 'me', this: true, added: 5 },
    { label: 'writer', primary: true, added: 3 },
    { label: 'new', added: 9 },
  ]);
  assert.deepEqual(rows.map((r) => r.label), ['me', 'writer', 'old', 'new']);
  assert.deepEqual(deviceRows(null), []);
});

test('the card asks the node for the list, the code and the yes, and says what the new device gets', () => {
  const card = read('components/DevicesCard.svelte');
  assert.match(card, /App\.GetDevices\(/);
  assert.match(card, /App\.LinkDeviceScan\(/);
  assert.match(card, /App\.LinkDeviceConfirm\(/);
  assert.match(card, /devices\.warn/);
  assert.match(read('views/Settings.svelte'), /shown\('devices'\)/);
});

test('every text of the card exists in both languages', () => {
  const ns = read('i18n/ns/devices.js');
  const used = [...read('components/DevicesCard.svelte').matchAll(/'(devices\.[a-zA-Z]+)'/g)].map((m) => m[1]);
  for (const key of new Set(used)) assert.equal(ns.split(`'${key}'`).length - 1, 2, key);
});

test('the hint about the other device is not shown on a phone', () => {
  assert.match(read('components/DevicesCard.svelte'), /\{#if !onPhone\(\)\}<p class="small muted">\{\$t\('devices\.linkHint'\)\}<\/p>\{\/if\}/);
});

test('the main device removes a lost one after a yes, and a removed copy says so and erases itself', () => {
  assert.equal(deviceRows([{ id: 'ed01', label: 'x' }])[0].id, 'ed01');
  const card = read('components/DevicesCard.svelte');
  assert.match(card, /devices\.revokeAsk[\s\S]*revoke\(d\.id\)/);
  assert.match(card, /App\.RevokeDevice\(/);
  const screen = read('components/DeviceRevoked.svelte');
  assert.match(screen, /state\.erase \? 'erasing' : 'kept'/);
  assert.match(screen, /App\.WipeRevokedDevice\(\)/);
  assert.match(screen, /devices\.gone'/);
  assert.match(read('views/Chats.svelte'), /<DeviceRevoked/);
});

test('the takeover is offered only where the core allows it, and is confirmed with the password', () => {
  const card = read('components/DevicesCard.svelte');
  assert.match(card, /canTakeOver = !!\(await App\.GetDeviceState\(\)\)\?\.canTakeOver/);
  assert.match(card, /\{#if canTakeOver\}/);
  assert.match(card, /App\.TakeOverAccount\(takePassword\)/);
  assert.match(card, /devices\.takeOverWarn/);
  assert.match(card, /!onPhone\(\) && !takePassword/);
});

test('after a takeover the window says whom the old devices are still on for', () => {
  const texts = read('i18n/ns/devices.js');
  assert.ok(texts.includes('Прежние устройства будут отключены у собеседников, когда это устройство свяжется с ними. Напишите важным контактам и войдите в свои пространства по ссылкам.'));
  assert.ok(texts.includes('The old devices are cut off for the people you talk to once this device gets in touch with them. Write to the contacts that matter and join your spaces by their links.'));
  assert.match(read('components/DevicesCard.svelte'), /notice = \$t\('devices\.takenOver'\)/);
});
