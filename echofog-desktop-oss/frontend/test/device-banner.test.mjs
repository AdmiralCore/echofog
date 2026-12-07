import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { showDeviceBanner, offersTakeOver } from '../src/lib/devicebanner.js';
import chats from '../src/lib/i18n/ns/chats.js';

const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the banner shows only when the core says this device is read-only', () => {
  assert.equal(showDeviceBanner({ devices: 2, primary: false, readOnly: true }), true);
  assert.equal(showDeviceBanner({ devices: 2, primary: true, readOnly: false }), false);
  assert.equal(showDeviceBanner({ devices: 1, primary: true, readOnly: false }), false);
  assert.equal(showDeviceBanner(null), false, 'no answer yet: no flash');
});

test('a profile restored from the phrase is told how to go on without the old device', () => {
  assert.equal(offersTakeOver({ readOnly: true, canTakeOver: true }), true);
  assert.equal(offersTakeOver({ readOnly: true, canTakeOver: false }), false, 'a linked device keeps waiting for the main one');
  assert.equal(offersTakeOver({ readOnly: false, canTakeOver: true }), false);
  assert.equal(offersTakeOver(null), false);
  const banner = read('components/DeviceBanner.svelte');
  assert.match(banner, /\{#if offersTakeOver\(state\)\}[\s\S]*devices\.restored[\s\S]*<button[^>]*on:click=\{openDevices\}[\s\S]*devices\.restoredGo[\s\S]*\{\/if\}/);
  assert.match(banner, /focus\.set\('devices'\)[\s\S]*view\.set\('settings'\)/);
  assert.match(read('views/Settings.svelte'), /\$focus === 'devices'/);
  assert.equal(chats.ru['devices.restored'], 'Если прежнего устройства нет — сделайте это устройство основным в настройках устройств');
  assert.ok(chats.ru['devices.restoredGo'] && chats.en['devices.restored'] && chats.en['devices.restoredGo']);
});

test('the chat list carries the banner; the banner itself never switches the main device', () => {
  assert.match(read('views/Chats.svelte'), /<DeviceBanner/);
  const banner = read('components/DeviceBanner.svelte');
  assert.match(banner, /App\.GetDeviceState/);
  assert.doesNotMatch(banner, /MakeDevicePrimary|TakeOverAccount/, 'the switch is confirmed in the devices card only');
});

test('the texts are the agreed ones', () => {
  assert.equal(chats.ru['devices.readOnly'], 'Этот аккаунт уже открыт на другом устройстве: здесь пока только чтение. Полная работа на нескольких устройствах — скоро');
  assert.equal(chats.ru['devices.makePrimary'], 'Сделать это устройство основным');
  assert.ok(chats.en['devices.readOnly'] && chats.en['devices.makePrimary']);
});
