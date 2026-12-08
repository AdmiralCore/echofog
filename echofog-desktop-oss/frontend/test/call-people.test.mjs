import { callSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { writable, get } from './svelte-store-stub.mjs';
import * as labels from '../src/lib/labels.js';

// CALL-NAMES-1: a member of a call is shown by name and picture: the alias of the contact, else the
// published profile (the core sends it with the roster), else a short ID; a device whose account
// nobody can tell is "an unknown participant". The real stores run here; their imports are stubbed.

const ANN = 'ann-node', BOB = 'bob-node', ANN_DEV = 'ann-device', BOB_DEV = 'bob-device', LOST = 'lost-device-0001';
let nodes;
const stubs = {
  '@wailsjs/go/main/App': { GetContacts: async () => [{ peer_id: BOB, alias: 'Сосед' }], GetMyID: async () => 'me-node' },
  '../i18n/index.js': { lang: writable('ru'), tr: (k) => k },
  '../labels.js': labels,
};
globalThis.__stub = (spec) => (spec.endsWith('/callnodes.js') ? nodes : stubs[spec] || {});

const load = async () => {
  nodes = await import('../src/lib/stores/callnodes.js?stubbed');
  const peers = await import('../src/lib/stores/peers.store.js?stubbed');
  await peers.loadPeerDirectory();
  return peers;
};
const roster = (name, avatar) => [
  { peer: ANN_DEV, node: ANN, name, avatar },
  { peer: BOB_DEV, node: BOB, name: 'Борис', avatar: 'data:image/png;base64,Qg==' },
];

test('the alias of a contact comes first, then the published name, then a short ID', async () => {
  const peers = await load();
  nodes.rememberCallPeople(roster('Аня', 'data:image/png;base64,QQ=='), []);
  const name = get(peers.peerName);
  assert.equal(name(BOB_DEV), 'Сосед');
  assert.equal(name(ANN_DEV), 'Аня');
  assert.equal(name(ANN), 'Аня', 'a roll of the dice names the account');
  assert.equal(get(peers.peerAvatar)(ANN_DEV), 'data:image/png;base64,QQ==');
  assert.equal(get(peers.peerAvatar)(BOB_DEV), 'data:image/png;base64,Qg==', 'a contact without a picture keeps the published one');
});

test('a name changed during the call replaces the row; a name taken away leaves the short ID', async () => {
  const peers = await load();
  nodes.rememberCallPeople(roster('Аня', ''), []);
  nodes.rememberCallPeople(roster('Анна', ''), []);
  assert.equal(get(peers.peerName)(ANN_DEV), 'Анна');
  nodes.rememberCallPeople(roster(undefined, undefined), []);
  assert.equal(get(peers.peerName)(ANN_DEV), peers.shortId(ANN));
});

test('a device of no known account is an unknown participant with a short ID, until it is known', async () => {
  const peers = await load();
  nodes.rememberCallPeople([], [LOST]);
  assert.equal(get(peers.peerName)(LOST), 'call.unknownMember · ' + peers.shortId(LOST));
  nodes.rememberCallPeople([{ peer: LOST, node: ANN, name: 'Аня' }], []);
  assert.equal(get(peers.peerName)(LOST), 'Аня');
});

test('the roster is read again while a call lasts, and no longer after it', async () => {
  const peers = await load();
  const state = writable({ inCall: false });
  let tick = null, cleared = 0, reads = 0;
  const timers = { set: (f) => { tick = f; return 7; }, clear: () => { cleared++; tick = null; } };
  const stop = nodes.followCallPeople(state, async () => { reads++; return { people: [{ peer: ANN_DEV, node: ANN, name: 'Яна' }] }; }, 10000, timers);
  assert.equal(tick, null, 'nothing runs outside a call');
  state.set({ inCall: true });
  state.set({ inCall: true, isMicMuted: true });
  await tick();
  assert.equal(reads, 1);
  assert.equal(get(peers.peerName)(ANN_DEV), 'Яна', 'what the roster says now shows');
  state.set({ inCall: false });
  assert.equal(cleared, 1);
  assert.equal(tick, null);
  stop();
});

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the roster, the faces of a call and the words are wired', () => {
  assert.match(callSource(), /rememberCallPeople\(r\.people, r\.unknown\)/);
  assert.match(src('stores/call.store.js'), /followCallPeople\(callState, /);
  assert.match(src('components/call/ParticipantMenu.svelte'), /src=\{\$peerAvatar\(peer\)\}/);
  assert.match(src('components/call/StagePanel.svelte'), /src=\{\$peerAvatar\(h\.peer\)\}/);
  assert.match(src('components/call/StagePanel.svelte'), /src=\{\$peerAvatar\(p\)\}/);
  assert.match(src('components/ui/CallOverlay.svelte'), /src=\{\$peerAvatar\(p\)\}/);
  const words = src('i18n/ns/call.js');
  assert.match(words, /'call\.unknownMember': 'Unknown participant'/);
  assert.match(words, /'call\.unknownMember': 'Неизвестный участник'/);
});
