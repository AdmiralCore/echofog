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

import { reportText, refreshFunds, features } from '../src/lib/features.js';

const REPORT = 'app: v0.1.0\nnat: cone\nvpn: connected, exit ok  whole computer: no  kill switch: yes  blocked: no\nrecent problems:\n  12:01 WARN x\n';

test('the report has no VPN line while the VPN is hidden, and keeps everything else', () => {
  const t = reportText(REPORT, { vpn: false });
  assert.ok(!/vpn:/.test(t));
  assert.ok(t.includes('nat: cone') && t.includes('recent problems:') && t.includes('WARN x'));
});

test('with the VPN shown the report is untouched', () => {
  assert.equal(reportText(REPORT, { vpn: true }), REPORT);
});

// the funds check: once a day, never says "no funds" when it could not read
const memory = () => { const m = {}; return { getItem: (k) => m[k] ?? null, setItem: (k, v) => { m[k] = v; } }; };
const flags = () => { let v; features.subscribe((x) => (v = x))(); return v; };
const app = (ton, vault) => ({
  GetTonBalance: async () => { if (ton instanceof Error) throw ton; return ton; },
  GetVault: async () => { if (vault instanceof Error) throw vault; return vault; },
});

test('funds: a balance, or only a vault deposit, are found', async () => {
  await refreshFunds(app({ ton: '2.5', usdt: '0' }, { depositTon: '0' }), 'p', { storage: memory(), now: 1 });
  assert.equal(flags().funds, true);
  await refreshFunds(app({ ton: '0', usdt: '0' }, { depositTon: '3' }), 'q', { storage: memory(), now: 1 });
  assert.equal(flags().funds, true);
  await refreshFunds(app({ ton: '0', usdt: '0' }, { depositTon: '0' }), 'r', { storage: memory(), now: 1 });
  assert.equal(flags().funds, false);
});

test('funds: a read that fails does not hide money that was seen', async () => {
  const storage = memory();
  const DAY = 24 * 3600 * 1000;
  await refreshFunds(app({ ton: '1', usdt: '0' }, { depositTon: '0' }), 'p', { storage, now: 0 });
  assert.equal(flags().funds, true);
  features.update((c) => ({ ...c, funds: false }));
  await refreshFunds(app(new Error('offline'), new Error('offline')), 'p', { storage, now: DAY + 1 });
  assert.equal(flags().funds, true, 'the earlier answer stays');
});

test('funds: the network is asked once a day', async () => {
  const storage = memory();
  let asked = 0;
  const a = { GetTonBalance: async () => { asked++; return { ton: '0' }; }, GetVault: async () => ({ depositTon: '0' }) };
  await refreshFunds(a, 'p', { storage, now: 0 });
  await refreshFunds(a, 'p', { storage, now: 1000 });
  assert.equal(asked, 1);
  await refreshFunds(a, 'p', { storage, now: 25 * 3600 * 1000 });
  assert.equal(asked, 2);
});

import { fundsUnknownShown } from '../src/lib/features.js';

test('a balance that could not be read, with no earlier answer, is unknown, not "no funds"', async () => {
  features.set({ vpn: false, wallet: false, funds: false, fundsUnknown: false });
  await refreshFunds(app(new Error('offline'), new Error('offline')), 'fresh-profile', { storage: memory(), now: 1 });
  assert.equal(flags().funds, false);
  assert.equal(flags().fundsUnknown, true);
  assert.equal(fundsUnknownShown(flags()), true);
  assert.equal(viewAllowed('wallet', flags()), true, 'the way to the wallet stays');
});

test('force asks again even inside the day', async () => {
  const storage = memory();
  await refreshFunds(app({ ton: '0' }, { depositTon: '0' }), 'p', { storage, now: 0 });
  assert.equal(flags().funds, false);
  await refreshFunds(app({ ton: '5' }, { depositTon: '0' }), 'p', { storage, now: 1000, force: true });
  assert.equal(flags().funds, true);
});

test('the report loses every VPN line while the VPN is hidden', () => {
  const t = reportText('a: 1\nvpn: off\nvpn switches: 2\nwhole computer: no\nstreams the exit refused: 1\nnat: cone\n', { vpn: false });
  assert.equal(t, 'a: 1\nnat: cone\n');
});
