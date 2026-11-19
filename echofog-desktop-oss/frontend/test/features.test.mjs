import { test } from 'node:test';
import assert from 'node:assert/strict';
import { railDestinations, bottomItems, hotkeyView, viewAllowed, hasFunds, fundsMenuShown } from '../src/lib/features.js';

// UI-HIDE-1: the VPN and the wallet sections are hidden unless their flags are on; the places of the messenger stay.

const OFF = { vpn: false, wallet: false, funds: false };
const ids = (l) => l.map((x) => x.id);

test('with the flags off the rail has no VPN and no wallet', () => {
  assert.deepEqual(ids(railDestinations(OFF)), []);
});

test('with the flags on the rail has them, with their keys', () => {
  const d = railDestinations({ vpn: true, wallet: true });
  assert.deepEqual(ids(d), ['proxy', 'wallet']);
  assert.deepEqual(d.map((x) => x.key), ['Ctrl+2', 'Ctrl+3']);
});

test('each flag alone shows only its own section', () => {
  assert.deepEqual(ids(railDestinations({ vpn: true })), ['proxy']);
  assert.deepEqual(ids(railDestinations({ wallet: true })), ['wallet']);
});

test('the bottom bar of a narrow window follows the flags and keeps chats and settings', () => {
  assert.deepEqual(ids(bottomItems(OFF)), ['chats', 'settings']);
  assert.deepEqual(ids(bottomItems({ vpn: true, wallet: true })), ['chats', 'proxy', 'wallet', 'settings']);
});

test('Ctrl+2 and Ctrl+3 do nothing while their section is hidden; Ctrl+1 and Ctrl+, stay', () => {
  assert.equal(hotkeyView('2', OFF), null);
  assert.equal(hotkeyView('3', OFF), null);
  assert.equal(hotkeyView('1', OFF), 'chats');
  assert.equal(hotkeyView(',', OFF), 'settings');
});

test('with the flags on the keys open the sections as before', () => {
  const on = { vpn: true, wallet: true };
  assert.equal(hotkeyView('2', on), 'proxy');
  assert.equal(hotkeyView('3', on), 'wallet');
});

test('a hidden section cannot be shown even if the view was set to it', () => {
  assert.equal(viewAllowed('proxy', OFF), false);
  assert.equal(viewAllowed('wallet', OFF), false);
  assert.equal(viewAllowed('chats', OFF), true);
  assert.equal(viewAllowed('settings', OFF), true);
  assert.equal(viewAllowed('proxy', { vpn: true }), true);
});

// money must not vanish with the section: with funds the wallet opens (from the settings), without the rail item
test('a wallet with funds stays reachable while hidden, the VPN does not', () => {
  const f = { vpn: false, wallet: false, funds: true };
  assert.equal(viewAllowed('wallet', f), true);
  assert.equal(viewAllowed('proxy', f), false);
  assert.deepEqual(ids(railDestinations(f)), []);
  assert.equal(hotkeyView('3', f), null);
});

test('funds are told from the balance, the USDT and the vault deposit', () => {
  assert.equal(hasFunds({ ton: '0', usdt: '0', deposit: '0' }), false);
  assert.equal(hasFunds({ ton: '0.000000001' }), true);
  assert.equal(hasFunds({ ton: '0', usdt: '1.5' }), true);
  assert.equal(hasFunds({ ton: '0', usdt: '0', deposit: '2' }), true);
  assert.equal(hasFunds({}), false);
  assert.equal(hasFunds(null), false);
  assert.equal(hasFunds({ ton: '0.00', usdt: '0.000000', deposit: '0.0' }), false);
});

test('the "wallet with funds" item shows only while the wallet is hidden and there are funds', () => {
  assert.equal(fundsMenuShown({ wallet: false, funds: true }), true);
  assert.equal(fundsMenuShown({ wallet: false, funds: false }), false);
  assert.equal(fundsMenuShown({ wallet: true, funds: true }), false);
});
