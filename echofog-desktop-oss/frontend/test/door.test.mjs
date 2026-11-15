import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import call from '../src/lib/i18n/ns/call.js';
import chats from '../src/lib/i18n/ns/chats.js';
import { fromGroupEvent, createBus } from '../src/lib/callevents.js';
import {
  closedDefault, setClosedDefault, doorReduce, newDoor, isDoorCall, knockWaitLeft, doorOutside, DOOR_LIMIT, KNOCK_EVERY_MS, DOOR_PHASES,
} from '../src/lib/door.js';

// The door of a voice room (MSG-KNOCK-1): no refusal, a dismissed knock tells the knocker nothing.

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
const base = { kind: 'calldoor', groupId: 'g1', room: 'r1', callId: 'd1.abc' };
const run = (events, door = null, at = 1_000_000) => events.reduce((d, e) => doorReduce(d, fromGroupEvent({ ...base, ...e }), at), door);

test('every call.knock.* key RoomDoor.svelte uses exists in ru and en', () => {
  const svelte = src('components/call/RoomDoor.svelte');
  const keys = [...new Set([...svelte.matchAll(/call\.knock\.[A-Za-z]+/g)].map((m) => m[0]))];
  assert.ok(keys.length >= 6);
  for (const k of keys) {
    assert.ok(call.en[k], `en misses ${k}`);
    assert.ok(call.ru[k], `ru misses ${k}`);
  }
  // and nothing about a refusal, a mode or who opens
  for (const k of Object.keys(call.en).concat(Object.keys(call.ru))) {
    if (k.startsWith('call.knock.')) assert.doesNotMatch(k, /den|mode|who/i, k);
  }
});

test('a "calldoor" group event is an event of the bus, with a known phase only', () => {
  for (const phase of DOOR_PHASES) {
    assert.deepEqual(fromGroupEvent({ ...base, from: 'n1', phase }), { type: 'door', group: 'g1', room: 'r1', callId: 'd1.abc', from: 'n1', phase });
  }
  assert.equal(fromGroupEvent({ ...base, phase: 'denied' }), null);
  assert.equal(fromGroupEvent({ ...base, phase: '' }), null);
  let got = null;
  const bus = createBus();
  bus.on('door', (e) => (got = e));
  bus.emit('door', fromGroupEvent({ ...base, from: 'n1', phase: 'knock' }));
  assert.equal(got.phase, 'knock');
});

test('the store handles knock, cancel, waiting, admitted and closed, and never makes a denied state', () => {
  let d = run([{ from: 'k1', phase: 'knock' }, { from: 'k2', phase: 'knock' }]);
  assert.equal(d.role, 'opener');
  assert.deepEqual(d.pending.map((k) => k.node), ['k1', 'k2']);
  d = run([{ from: 'k1', phase: 'cancel' }], d);
  assert.deepEqual(d.pending.map((k) => k.node), ['k2']);

  let k = run([{ phase: 'waiting' }], null, 5000);
  assert.equal(k.status, 'waiting');
  assert.equal(k.role, 'knocker');
  assert.ok(doorOutside(k));
  assert.equal(run([{ phase: 'admitted' }], k).status, 'admitted');
  assert.equal(run([{ phase: 'closed' }], k).status, 'closed');
  assert.equal(doorOutside(newDoor()), false);

  const all = [d, k, run([{ phase: 'admitted' }], k), run([{ phase: 'closed' }], k)];
  for (const x of all) assert.doesNotMatch(JSON.stringify(x), /denied/);
  assert.doesNotMatch(src('door.js') + src('stores/call.store.js') + src('components/call/RoomDoor.svelte'), /denied|setRoomDoorMode|whoOpens/);
});

test('the list of knockers holds at most 16 and one row per person', () => {
  const evs = Array.from({ length: 30 }, (_, i) => ({ from: 'k' + i, phase: 'knock' }));
  let d = run(evs);
  assert.equal(d.pending.length, DOOR_LIMIT);
  assert.equal(d.pending[DOOR_LIMIT - 1].node, 'k29');
  d = run([{ from: 'k29', phase: 'knock' }], d);
  assert.equal(d.pending.length, DOOR_LIMIT);
});

test('the knock-again button waits twenty seconds after a knock', () => {
  const k = run([{ phase: 'waiting' }], null, 100_000);
  assert.equal(knockWaitLeft(k, 100_000), 20);
  assert.equal(knockWaitLeft(k, 100_000 + KNOCK_EVERY_MS - 1), 1);
  assert.equal(knockWaitLeft(k, 100_000 + KNOCK_EVERY_MS), 0);
  assert.equal(knockWaitLeft(null), 0);
  assert.match(src('components/call/RoomDoor.svelte'), /disabled=\{wait > 0/);
});

test('a door call is one whose ID starts with d1.', () => {
  assert.ok(isDoorCall('d1.x'));
  assert.ok(!isDoorCall('call_room_x'));
  assert.ok(!isDoorCall(undefined));
});

test('a dismissed knock sends nothing to the knocker', () => {
  const store = src('stores/call.store.js');
  const body = (name) => {
    const i = store.indexOf('export async function ' + name);
    assert.ok(i >= 0, name);
    return store.slice(i, store.indexOf('\n}\n', i));
  };
  const dismiss = body('dismissDoorKnock');
  assert.deepEqual([...dismiss.matchAll(/App\.(\w+)/g)].map((m) => m[1]), ['DoorDismiss']);
  assert.doesNotMatch(dismiss, /Send|Message|Notify|Invite|Answer/);
  // the only calls of the door to the node: admit, dismiss, waiting, cancel (the knocker's own), start
  const used = new Set([...store.matchAll(/App\.(Door\w+|StartDoorRoomCall)/g)].map((m) => m[1]));
  assert.deepEqual([...used].sort(), ['DoorAdmit', 'DoorDismiss', 'DoorKnockCancel', 'DoorWaiting', 'StartDoorRoomCall']);
  // the component dismisses only through the store
  assert.match(src('components/call/RoomDoor.svelte'), /dismissDoorKnock\(k\.node\)/);
  assert.doesNotMatch(src('components/call/RoomDoor.svelte'), /App\./);
});

test('the door scene respects reduced motion and the room start has a way in', () => {
  const svelte = src('components/call/RoomDoor.svelte');
  assert.match(svelte, /reduceMotionPref/);
  assert.match(svelte, /\.still/);
  assert.match(svelte, /prefers-reduced-motion/);
  assert.match(src('stores/call.store.js'), /export async function startDoorRoom/);
});

test('a room is marked closed on this device only, and the keys of the switch exist in ru and en', () => {
  const mem = new Map();
  const storage = { getItem: (k) => (mem.has(k) ? mem.get(k) : null), setItem: (k, v) => mem.set(k, v) };
  assert.equal(closedDefault('g1', 'r1', storage), false);
  setClosedDefault('g1', 'r1', true, storage);
  assert.equal(closedDefault('g1', 'r1', storage), true);
  assert.equal(closedDefault('g1', 'r2', storage), false);
  assert.equal(closedDefault('g2', 'r1', storage), false);
  setClosedDefault('g1', 'r1', false, storage);
  assert.equal(closedDefault('g1', 'r1', storage), false);
  for (const k of ['chats.newClosedRoom', 'chats.closedRoomHint']) {
    assert.ok(chats.en[k], `en misses ${k}`);
    assert.ok(chats.ru[k], `ru misses ${k}`);
  }
  assert.match(chats.ru['chats.newClosedRoom'], /Закрытая комната \(вход по стуку\)/);
  assert.match(chats.ru['chats.closedRoomHint'], /хозяин звонка или админ группы/);
});
