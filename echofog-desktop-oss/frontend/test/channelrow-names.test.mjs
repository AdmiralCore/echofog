import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { installDom, fakeClock, mount, unmountAll, byClass, all, flush, spyComponent } from './ui-harness.mjs';
import { SvelteComponent, init, safe_not_equal, element, insert, detach, attr } from 'svelte/internal';
import * as labels from '../src/lib/labels.js';

// CALL-NAMES-1 (return 1): the list of who is in the room, beside the channels, names the people of the call
// I am in the way the roster does: my alias of a contact, else the published name, else a short ID. The real
// row and the real name stores run here.

installDom();
fakeClock();

/** An avatar that shows what it was given. */
class AvatarProbe extends SvelteComponent {
  constructor(o) {
    super();
    init(this, o, (self, $$props, $$invalidate) => {
      let { src = '', name = '' } = $$props;
      self.$$set = (p) => { if ('src' in p) $$invalidate(0, (src = p.src)); if ('name' in p) $$invalidate(1, (name = p.name)); };
      return [src, name];
    }, (ctx) => {
      let el;
      const show = (c) => { attr(el, 'data-src', c[0]); attr(el, 'data-name', c[1]); };
      return { c() { el = element('i'); show(ctx); }, m(t, a) { insert(t, el, a); }, p(c) { show(c); }, i() {}, o() {}, d(d) { if (d) detach(el); } };
    }, safe_not_equal, { src: 0, name: 1 });
  }
}

const { writable } = await import('./svelte-store-stub.mjs');
const ME = 'me-node', ANN = 'ann-node-000000000001', BOB = 'bob-node-000000000002';
const MY_DEV = 'my-device', ANN_DEV = 'ann-device', BOB_DEV = 'bob-device', LOST = 'lost-device-000000000009';
const FACE = 'data:image/png;base64,QQ==';
let nodes, peers;
const stubs = {
  '@wailsjs/go/main/App': { GetContacts: async () => [{ peer_id: BOB, alias: 'Сосед' }], GetMyID: async () => ME },
  '../i18n/index.js': { lang: writable('ru'), tr: (k) => k },
  '../labels.js': labels,
  '../../i18n/index.js': { t: writable((k) => k) },
  '../../platform.js': { offers: () => true },
  '../../notifychoices.js': { badgeLabels: () => ({ n: '', at: '' }) },
  '../../stores/chats.js': { activeChannel: writable(''), openChannel() {}, voiceRoster: writable({}) },
  '../../stores/session.js': { me: writable({ id: ME }) },
  '../../services/call.service.js': { callState: writable({ self: MY_DEV, members: [MY_DEV, ANN_DEV, BOB_DEV, LOST] }) },
  '../../stores/call.store.js': { isCallActive: writable(true), peerInfo: writable({ chatId: 'g:1' }), stageExpanded: writable(false) },
  '../../components/ui/Avatar.svelte': { default: AvatarProbe },
  '../../components/ui/Icon.svelte': { default: spyComponent('icon') },
  // what the chat knows names direct chats only: nobody here has one
  './context.js': { useChat: () => ({ nameOf: writable((id) => 'chat:' + id) }) },
};
globalThis.__stub = (spec) => {
  if (spec.endsWith('/callnodes.js')) return nodes;
  if (spec.endsWith('/peers.store.js')) return peers;
  return stubs[spec] || {};
};
nodes = await import('../src/lib/stores/callnodes.js?stubbed');
peers = await import('../src/lib/stores/peers.store.js?stubbed');
const { default: ChannelRow } = await import('../src/lib/features/chat/ChannelRow.svelte');
await peers.loadPeerDirectory();

afterEach(unmountAll);

const text = (el) => all(el, () => true).flatMap((e) => e.childNodes.filter((c) => c.nodeType === 3).map((c) => c.data)).join('');
const rows = (m) => byClass(m.target, 'who-in').map((row) => {
  const face = all(row, (e) => e.tagName === 'I')[0];
  return { label: text(row).trim(), src: face.getAttribute('data-src') || '' };
});

test('in the room I am in, the side list names people as the roster does, with their pictures', () => {
  nodes.rememberCallPeople([
    { peer: MY_DEV, node: ME },
    { peer: ANN_DEV, node: ANN, name: 'Аня', avatar: FACE },
    { peer: BOB_DEV, node: BOB, name: 'Борис' },
  ], [LOST]);
  const m = mount(ChannelRow, { ch: { id: 'v1', voice: true, name: 'Room', canJoin: true }, conv: { id: 'g:1', can: { call: true } }, inRoom: 'v1' });
  const got = rows(m);
  assert.deepEqual(got.map((r) => r.label), ['chats.You', 'Аня', 'Сосед', 'call.unknownMember · ' + peers.shortId(LOST)]);
  assert.equal(got[1].src, FACE);
  nodes.rememberCallPeople([{ peer: ANN_DEV, node: ANN, name: 'Анна', avatar: FACE }], []);
  flush();
  assert.equal(rows(m)[1].label, 'Анна', 'a name changed during the call replaces the row');
});
