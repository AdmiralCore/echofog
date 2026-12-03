import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { writable, get } from './svelte-store-stub.mjs';

// ID-V2-1: a call names its members by device; the roster says whose account each device is. The window
// takes the name and "You" from the account. The real stores run here; their imports are stubbed.

const ME = 'me-node', BOB = 'bob-node', MY_DEV = 'my-device', BOB_PHONE = 'bob-phone', BOB_DESK = 'bob-desk';
const chats = writable([{ kind: 'direct', peerId: BOB, name: 'Боб' }]);
let nodes;
const stubs = {
  '@wailsjs/go/main/App': { GetContacts: async () => [{ peer_id: BOB, alias: 'Боб', avatar_base64: 'pic' }], GetMyID: async () => ME },
  '../i18n/index.js': { lang: writable('ru'), tr: (k) => k },
  './chats.js': { chats },
  '../format.js': { short: (id) => 'short:' + id },
};
globalThis.__stub = (spec) => (spec.endsWith('/callnodes.js') ? nodes : stubs[spec] || {});

const load = async () => {
  nodes = await import('../src/lib/stores/callnodes.js?stubbed');
  const peers = await import('../src/lib/stores/peers.store.js?stubbed');
  const people = await import('../src/lib/stores/people.js?stubbed');
  await peers.loadPeerDirectory();
  nodes.rememberCallPeople([{ peer: MY_DEV, node: ME }, { peer: BOB_PHONE, node: BOB }, { peer: BOB_DESK, node: BOB }]);
  return { peers, people };
};

test('a call member is named after the account behind its device', async () => {
  const { peers, people } = await load();
  const name = get(peers.peerName);
  assert.equal(name(MY_DEV), 'chats.You');
  assert.equal(name(ME), 'chats.You');
  assert.equal(name(BOB_PHONE), 'Боб');
  assert.equal(name(BOB_DESK), 'Боб');
  assert.equal(get(peers.peerAvatar)(BOB_PHONE), 'pic');
  assert.equal(get(people.nameOf)(BOB_DESK), 'Боб');
});

test('a later roster adds to what is known; a member nobody named stays as it is', async () => {
  const { peers } = await load();
  nodes.rememberCallPeople([]);
  nodes.rememberCallPeople(undefined);
  assert.equal(get(peers.peerName)(BOB_PHONE), 'Боб', 'a member who left keeps the name');
  assert.match(get(peers.peerName)('someone-else-device'), /^some/);
});

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the roster feeds the names, and my own row in a room is "You" by account', () => {
  assert.match(src('services/call.service.js'), /rememberCallPeople\(r\.people\)/);
  assert.match(src('features/chat/ChannelRow.svelte'), /\$accountOf\(id\) === \$me\.id/);
});
