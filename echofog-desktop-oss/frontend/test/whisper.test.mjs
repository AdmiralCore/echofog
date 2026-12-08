import { test } from 'node:test';
import assert from 'node:assert/strict';
import { HOLD_MS, isWhisperEvent, reduceWhisperers, pressMode, markerOf } from '../src/lib/whisper.js';
import { fromGroupEvent, SWITCHES, EVENT_TYPES, createBus, dispatchGroupEvent, switchKey } from '../src/lib/callevents.js';
import call from '../src/lib/i18n/ns/call.js';
const { en, ru } = call;

const ev = (phase, from = 'a'.repeat(64)) => ({ kind: 'callwhisper', groupId: 'g1', room: 'r1', callId: 'c1', from, phase });

test('a press must be held before it is a whisper', () => {
  assert.ok(HOLD_MS >= 150 && HOLD_MS <= 500);
});

test('the node tells the screen a whisper to this node starts and ends; only the node can', () => {
  assert.ok(isWhisperEvent(ev('start')));
  assert.ok(isWhisperEvent(ev('end')));
  assert.ok(!isWhisperEvent(ev('pause')));
  assert.ok(!isWhisperEvent({ kind: 'callwhisper', phase: 'start' }));
  assert.ok(!isWhisperEvent(null));
});

test('the whisperers follow start and end, and are bounded', () => {
  let cur = [];
  cur = reduceWhisperers(cur, ev('start', 'p1'));
  cur = reduceWhisperers(cur, ev('start', 'p1')); // a repeat changes nothing
  assert.deepEqual(cur, ['p1']);
  cur = reduceWhisperers(cur, ev('end', 'p2')); // an end that was never seen
  assert.deepEqual(cur, ['p1']);
  cur = reduceWhisperers(cur, ev('end', 'p1'));
  assert.deepEqual(cur, []);
  for (let i = 0; i < 50; i++) cur = reduceWhisperers(cur, ev('start', 'p' + i));
  assert.ok(cur.length <= 8, `${cur.length} whisperers kept`);
  assert.deepEqual(reduceWhisperers(['x'], { kind: 'callwhisper' }), ['x']);
});

test('a press on an avatar does nothing for oneself, for a muted or deafened node, and when the room turned whispers off', () => {
  const base = { self: 'me', peer: 'you', canWhisper: true, muted: false, deafened: false, switchOn: true };
  assert.equal(pressMode(base), 'hold');
  assert.equal(pressMode({ ...base, peer: 'me' }), 'none');
  assert.equal(pressMode({ ...base, peer: '' }), 'none');
  assert.equal(pressMode({ ...base, canWhisper: false }), 'none');
  assert.equal(pressMode({ ...base, muted: true }), 'none');
  assert.equal(pressMode({ ...base, deafened: true }), 'none');
  assert.equal(pressMode({ ...base, switchOn: false }), 'none');
  assert.equal(pressMode({ ...base, switchOn: undefined }), 'hold'); // a switch that was never set is on
});

test('the marker of an avatar: whispering to it, whispering to this node, or none', () => {
  assert.equal(markerOf('p', 'p', []), 'to');
  assert.equal(markerOf('p', '', ['p']), 'from');
  assert.equal(markerOf('p', 'q', ['r']), '');
  assert.equal(markerOf('p', '', []), '');
});

test('whisper is a type of the bus and a room switch of the registry', () => {
  assert.equal(EVENT_TYPES.whisper.screen, 'callwhisper');
  assert.equal(EVENT_TYPES.whisper.switch, 'whisper');
  assert.ok(SWITCHES.includes('whisper'));
  assert.equal(switchKey('whisper', 'on'), 'call.switch.whisper.on');
  const got = fromGroupEvent(ev('start'));
  assert.equal(got.type, 'whisper');
  assert.equal(got.phase, 'start');
  assert.equal(got.group, 'g1');
  assert.equal(fromGroupEvent(ev('pause')), null);
  assert.equal(fromGroupEvent({ kind: 'callwhisper', groupId: 'g', phase: 'start' }), null);
  const bus = createBus();
  let seen = null;
  bus.on('whisper', (e) => { seen = e; });
  assert.ok(dispatchGroupEvent(ev('end'), bus));
  assert.equal(seen.phase, 'end');
});

test('the words of whisper exist in both languages and are neutral', () => {
  const keys = Object.keys(en).filter((k) => k.startsWith('call.whisper.') || /whisper/i.test(k));
  assert.ok(keys.length >= 10);
  for (const k of keys) {
    assert.ok(ru[k] && ru[k].length > 0, `no Russian text for ${k}`);
  }
  // the Russian lines address the user without a gendered form of the verb
  for (const k of keys) assert.ok(!/\b(сделал|сделала|включил|включила|нажал|нажала)\b/i.test(ru[k]), `${k}: a gendered form`);
});
