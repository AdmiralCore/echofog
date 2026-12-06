import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { showDeviceBanner } from '../src/lib/devicebanner.js';
import chats from '../src/lib/i18n/ns/chats.js';

const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the banner shows only when the core says this device is read-only', () => {
  assert.equal(showDeviceBanner({ devices: 2, primary: false, readOnly: true }), true);
  assert.equal(showDeviceBanner({ devices: 2, primary: true, readOnly: false }), false);
  assert.equal(showDeviceBanner({ devices: 1, primary: true, readOnly: false }), false);
  assert.equal(showDeviceBanner(null), false, 'no answer yet: no flash');
});

test('the chat list carries the banner; it has no button until the history of the main device can be taken', () => {
  assert.match(read('views/Chats.svelte'), /<DeviceBanner/);
  const banner = read('components/DeviceBanner.svelte');
  assert.match(banner, /App\.GetDeviceState/);
  assert.doesNotMatch(banner, /MakeDevicePrimary|<button/, 'switching before the history is here would fork the log');
});

test('the texts are the agreed ones', () => {
  assert.equal(chats.ru['devices.readOnly'], 'Этот аккаунт уже открыт на другом устройстве: здесь пока только чтение. Полная работа на нескольких устройствах — скоро');
  assert.equal(chats.ru['devices.makePrimary'], 'Сделать это устройство основным');
  assert.ok(chats.en['devices.readOnly'] && chats.en['devices.makePrimary']);
});
