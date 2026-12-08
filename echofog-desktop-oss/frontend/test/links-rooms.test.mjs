import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { installDom, mount, unmountAll, byTag, flush } from './ui-harness.mjs';
import { moduleOf } from './hide-stubs.mjs';
import { splitByLink, listSections } from '../src/lib/requests.js';
import ns from '../src/lib/i18n/ns/chats.js';

// K9b: those who wrote by the public link, the hidden presence, and the second room of a voice channel.

installDom();
document.createEvent = () => ({ initCustomEvent(type, _b, _c, detail) { this.type = type; this.detail = detail; } });
document.hasFocus = () => false;
document.addEventListener = () => {};
document.removeEventListener = () => {};
globalThis.localStorage = { length: 0, key: () => null, getItem: () => null, setItem: () => {}, removeItem: () => {} };
globalThis.setInterval = () => 0;

const { writable, get } = await import('./svelte-store-stub.mjs');
const log = [];
const note = (name) => async (...a) => { log.push([name, ...a]); return true; };
const events = {};
const rows = [{ ref: { kind: 'direct', id: 'aa' }, name: 'A', request: true, asks: true, byLink: true, hidesPresence: true }];
const app = new Proxy({}, { get: (_t, name) => async () => (name === 'ChatList' ? rows : {}) });
const callState = writable({ inCall: false, connecting: false, callId: '', isCameraOn: false });
const peerInfo = writable({});
const common = {
  '../api.js': { App: app, errText: String, on: (name, f) => { events[name] = f; return () => {}; } },
  '../i18n/index.js': { t: writable((k) => k), tr: (k) => k, intlLocale: () => 'ru' },
  '../services/call.service.js': { callState, callService: { leaveCall: note('leaveMedia') } },
  './call.store.js': { peerInfo, endCall: note('endCall'), startCall: note('startCall'), ringIncoming: note('ring'), incomingCall: writable(null), declineIncomingCall: () => {}, convergeGroupCall: note('converge') },
  '../sounds.js': { play: (...a) => log.push(['sound', ...a]) },
  './rooms.js': { otherRoomSeen: note('otherRoomSeen'), followMove: note('followMove'), otherRoomEnded: note('otherRoomEnded') },
  // the components
  '../../stores/chats.js': { acceptRequest: note('accept'), dismissRequest: note('dismiss'), blockRequest: note('block'), unblockPeer: note('unblock') },
  '../../i18n/index.js': { t: writable((k, p) => (p ? k + ' ' + JSON.stringify(p) : k)) },
  '../../stores/protocol.js': { isV2: writable(true) },
  '../../api.js': { errText: String },
  '../../stores/dialog.js': { ask: async () => true },
};
const roomStub = { otherRoom: writable(null), goToOther: note('goToOther'), otherRoomView: (o) => (o ? { n: o.count } : null) };
common['../../stores/rooms.js'] = roomStub;
common['../../stores/call.store.js'] = { peerInfo };
common['../../services/call.service.js'] = { callState };
globalThis.__stub = (spec) => moduleOf(spec, common[spec] || {});

const chats = await import('../src/lib/stores/chats.js?stubbed');
const rooms = await import('../src/lib/stores/rooms.js?stubbed');
const { default: RequestBar } = await import('../src/lib/features/chat/RequestBar.svelte');
const { default: OtherRoomBar } = await import('../src/lib/features/chat/OtherRoomBar.svelte');
await chats.loadChats();

const settle = async () => { for (let i = 0; i < 12; i++) await Promise.resolve(); flush(); };
const text = (n) => (n.nodeType === 3 ? n.data : (n.childNodes || []).map(text).join(''));
const press = async (target, label) => {
  const b = byTag(target, 'button').find((e) => text(e).includes(label));
  assert.ok(b, 'no button ' + label + ' in ' + text(target));
  for (const f of b.handlers.click || []) f({ preventDefault() {}, stopPropagation() {} });
  await settle();
};
const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

beforeEach(() => { log.length = 0; unmountAll(); });

test('the new ones by the public link have their own section with a count', () => {
  const list = [{ id: 'a', request: true, byLink: true }, { id: 'b', request: true }, { id: 'c' }, { id: 'd', request: true, byLink: true, blocked: true }, { id: 'e', byLink: true }];
  const { fresh, rest } = splitByLink(list);
  assert.deepEqual(fresh.map((c) => c.id), ['a']);
  assert.deepEqual(rest.map((c) => c.id), ['b', 'c', 'd', 'e']);
  assert.match(read('views/Chats.svelte'), /sections = listSections\(/);
  const title = (k) => k;
  const shown = (withSpaces) => listSections({ spaces: [{ id: 'g', kind: 'group' }], people: list, withSpaces }, title).map((s) => [s.key, s.title, s.list.map((c) => c.id)]);
  assert.deepEqual(shown(false), [['bylink', 'chats.sectionByLink', ['a']], ['people', 'chats.sectionPeople', ['b', 'c', 'd', 'e']]]);
  assert.deepEqual(shown(true).map((s) => s[0]), ['spaces', 'bylink', 'people']);
  assert.deepEqual(listSections({ spaces: [], people: [], withSpaces: true }, title), []);
  assert.equal(ns.ru['chats.sectionByLink'], 'Новые по ссылке');
});

test('the list carries the mark of the link and the hidden presence', () => {
  const c = get(chats.chats)[0];
  assert.equal(c.byLink, true);
  assert.equal(c.presenceHidden, true);
});

test('in the chat of a new one: add and reject call their methods', async () => {
  const conv = { id: 'd:aa', kind: 'direct', request: true, asks: true, byLink: true, name: 'A' };
  const { target } = mount(RequestBar, { conv });
  await press(target, 'chats.byLinkAdd');
  assert.deepEqual(log.map((c) => c[0]), ['accept']);
  log.length = 0;
  await press(target, 'chats.byLinkReject');
  assert.deepEqual(log.map((c) => c[0]), ['dismiss']);
  assert.equal(ns.ru['chats.byLinkAdd'], 'Добавить');
  assert.equal(ns.ru['chats.byLinkReject'], 'Отклонить');
});

test('a missed call makes no sound', () => {
  events['call:missed']({ from: 'aa', callId: 'c1', timestamp: 1000 });
  assert.equal(log.some((c) => c[0] === 'sound' || c[0] === 'ring'), false);
});

test('the public link is revoked after a question, and a new one comes', () => {
  const view = read('views/Chats.svelte');
  assert.match(view, /App\.RevokePublicLink\(\)/);
  assert.equal(ns.ru['chats.linkNew'], 'Отозвать публичную ссылку');
});

test('the own presence can be hidden, and the screen says what stays', () => {
  const card = read('components/PrivacyCard.svelte');
  assert.match(card, /App\.GetHidePresence\(\)/);
  assert.match(card, /App\.SetHidePresence\(/);
  assert.equal(ns.ru['chats.hidePresence'], 'Не показывать моё присутствие');
  assert.match(ns.ru['chats.hidePresenceNote'], /квитанции доставки остаются/i);
  assert.ok(ns.en['chats.hidePresence'] && ns.en['chats.hidePresenceNote']);
  for (const m of ['GetHidePresence', 'SetHidePresence', 'RevokePublicLink']) assert.match(read('platform.js'), new RegExp('\\b' + m + '\\b'));
});

test('the node tells the window of a move and of another room', async () => {
  events['group:event']({ kind: 'callother', groupId: 'g', room: 'r', callId: 'c2', coordinator: 'k', count: 3 });
  await settle();
  assert.equal(log[0]?.[0], 'otherRoomSeen');
  log.length = 0;
  events['group:event']({ kind: 'callmove', groupId: 'g', room: 'r', callId: 'c2', coordinator: 'k' });
  await settle();
  assert.equal(log[0]?.[0], 'followMove');
  assert.equal(get(chats.chatNote), 'chats.note.movedRoom');
  assert.equal(ns.ru['chats.note.movedRoom'], 'Перешли в общую комнату');
});

const mine = () => {
  callState.set({ inCall: true, connecting: false, callId: 'c1', isCameraOn: false });
  peerInfo.set({ alias: 'Дом · Холл', chatId: 'g:g', room: 'r' });
};
const other = { kind: 'callother', groupId: 'g', room: 'r', callId: 'c2', coordinator: 'k', count: 3 };

test('another room of the channel: the banner shows it, going there takes the banner away', async () => {
  mine();
  rooms.otherRoomSeen(other);
  const view = () => rooms.otherRoomView(get(rooms.otherRoom), get(callState), get(peerInfo), 'g:g');
  assert.deepEqual(view(), { n: 3 });
  assert.equal(rooms.otherRoomView(get(rooms.otherRoom), get(callState), get(peerInfo), 'g:x'), null, 'another space');
  await rooms.goToOther();
  assert.deepEqual(log.map((c) => c[0]), ['endCall', 'startCall']);
  assert.deepEqual(log[1][1], { alias: 'Дом · Холл', callId: 'c2', coordinator: 'k', chatId: 'g:g', room: 'r' });
  assert.equal(get(rooms.otherRoom), null);
});

test('a room that ended takes the banner away', () => {
  mine();
  rooms.otherRoomSeen(other);
  rooms.otherRoomEnded('c2');
  assert.equal(get(rooms.otherRoom), null);
});

test('moved by the node: the media follow into the common room, the old call is not ended by us', async () => {
  mine();
  rooms.otherRoomSeen(other);
  assert.equal(await rooms.followMove({ groupId: 'g', room: 'r', callId: 'c2', coordinator: 'k' }), true);
  assert.deepEqual(log.map((c) => c[0]), ['leaveMedia', 'startCall']);
  assert.equal(get(rooms.otherRoom), null);
  log.length = 0;
  assert.equal(await rooms.followMove({ groupId: 'g', room: 'elsewhere', callId: 'c3', coordinator: 'k' }), false);
  assert.deepEqual(log, []);
});

test('the banner says how many are there and has the way there', async () => {
  roomStub.otherRoom.set({ count: 3 });
  const { target } = mount(OtherRoomBar, { conv: { id: 'g:g' } });
  assert.match(text(target), /chats\.otherRoom \{"n":3\}/);
  await press(target, 'chats.otherRoomGo');
  assert.deepEqual(log.map((c) => c[0]), ['goToOther']);
  assert.equal(ns.ru['chats.otherRoom'], 'В канале идёт ещё одна комната ({n})');
  assert.equal(ns.ru['chats.otherRoomGo'], 'Перейти');
  assert.match(read('views/Conversation.svelte'), /<OtherRoomBar /);
});
