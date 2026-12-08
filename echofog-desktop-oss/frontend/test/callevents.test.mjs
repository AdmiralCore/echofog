import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  EVENT_TYPES, SWITCHES, createBus, fromGroupEvent, dispatchGroupEvent, boundedPush, switchKey,
} from '../src/lib/callevents.js';
import call from '../src/lib/i18n/ns/call.js';

// The screen's one bus of call events (CALL-EVENTS-1, docs/protocol/v2/call-events.md §9).

const throwEv = { kind: 'callthrow', groupId: 'g1', room: 'room', from: 'n1', callId: 'c1', throw: 'tomato', target: 'p1' };

test('the registry of the screen names the throw and its switch', () => {
  assert.equal(EVENT_TYPES.throw.screen, 'callthrow');
  assert.ok(SWITCHES.includes('throw'));
});

test('a group event of the registry becomes an event of the bus, others are not events', () => {
  assert.deepEqual(fromGroupEvent(throwEv), { type: 'throw', group: 'g1', room: 'room', from: 'n1', callId: 'c1', throw: 'tomato', target: 'p1' });
  assert.equal(fromGroupEvent({ kind: 'message', groupId: 'g1' }), null);
  assert.equal(fromGroupEvent({ kind: 'call', groupId: 'g1' }), null, 'a call that starts is not an ephemeral event');
  assert.equal(fromGroupEvent({ kind: 'callnewthing', groupId: 'g1' }), null, 'a type this screen does not know is ignored');
  assert.equal(fromGroupEvent(null), null);
  assert.equal(fromGroupEvent(undefined), null);
});

test('a throw without a projectile or a target is not drawn', () => {
  assert.equal(fromGroupEvent({ ...throwEv, throw: '' }), null);
  assert.equal(fromGroupEvent({ ...throwEv, target: '' }), null);
});

test('the room switches come with the legacy throws member read as the throw switch', () => {
  const cfg = fromGroupEvent({ kind: 'callcfg', groupId: 'g1', room: 'room', callId: 'c1', throws: false });
  assert.equal(cfg.type, 'cfg');
  assert.deepEqual(cfg.switches, { throw: false });
  const more = fromGroupEvent({ kind: 'callcfg', groupId: 'g1', room: 'room', callId: 'c1', switches: { throw: true, doodle: false, nonsense: 5 } });
  assert.deepEqual(more.switches, { throw: true }, 'only the switches of the registry, only booleans');
  assert.deepEqual(fromGroupEvent({ kind: 'callcfg', groupId: 'g1', room: 'room' }).switches, {});
});

test('effects subscribe by type and stop when they unsubscribe', () => {
  const bus = createBus();
  const seen = [];
  const off = bus.on('throw', (e) => seen.push(e.target));
  const other = [];
  bus.on('cfg', (e) => other.push(e));
  assert.equal(dispatchGroupEvent(throwEv, bus), true);
  assert.deepEqual(seen, ['p1']);
  assert.equal(other.length, 0, 'an effect hears its own type only');
  off();
  dispatchGroupEvent(throwEv, bus);
  assert.deepEqual(seen, ['p1']);
  assert.equal(dispatchGroupEvent({ kind: 'message' }, bus), false);
});

test('one failing effect does not stop the others', () => {
  const bus = createBus();
  const seen = [];
  bus.on('throw', () => { throw new Error('boom'); });
  bus.on('throw', (e) => seen.push(e.from));
  dispatchGroupEvent(throwEv, bus);
  assert.deepEqual(seen, ['n1']);
});

test('what an effect draws at once is bounded, whatever arrives', () => {
  let list = [];
  for (let i = 0; i < 1000; i++) list = boundedPush(list, { id: i }, 8);
  assert.equal(list.length, 8);
  assert.equal(list[7].id, 999, 'the newest are kept');
  assert.deepEqual(boundedPush([1, 2, 3], 4, 3), [2, 3, 4]);
});

test('every room switch has a label and a hint in both languages, in a neutral form', () => {
  for (const name of SWITCHES) {
    for (const lang of ['en', 'ru']) {
      for (const part of ['on', 'off']) {
        const key = switchKey(name, part);
        assert.ok(call[lang][key], `${lang}: ${key}`);
      }
    }
  }
  assert.equal(switchKey('throw', 'off'), 'call.throw.disable', 'the throw keeps the keys of the first version');
});
