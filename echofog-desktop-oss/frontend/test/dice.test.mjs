import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  DICE_SIDES, DICE_KEYS, VOID_REASONS, MAX_ROLLS, ROLL_MS, validSides, cardFrom, reduceRolls, dropRoll, showFor, reasonKey, coinFaceKey,
  stillFace, rollStill, rollFrames,
} from '../src/lib/dice.js';
import { fromGroupEvent, SWITCHES, EVENT_TYPES, createBus, dispatchGroupEvent } from '../src/lib/callevents.js';
import dice from '../src/lib/i18n/ns/dice.js';

// Fair dice and a coin in a call: what the screen does with the node's "calldice" (docs/protocol/v2/dice.md §14).

const roll = (over = {}) => ({ roll: 'r1', opener: 'aa', sides: 20, phase: 'open', ...over });
const event = (d) => ({ kind: 'calldice', groupId: 'g', room: 'room', callId: 'c', from: 'aa', dice: d });

test('the dice and the coin are the seven of the spec', () => {
  assert.deepEqual(DICE_SIDES, [2, 4, 6, 8, 10, 12, 20]);
  for (const n of DICE_SIDES) assert.ok(validSides(n));
  for (const n of [0, 1, 3, 7, 100, '6', null]) assert.ok(!validSides(n), String(n));
});

test('an event of the node is drawn only when it is a roll of the seven', () => {
  assert.ok(fromGroupEvent(event(roll())));
  assert.equal(fromGroupEvent(event(roll({ sides: 7 }))), null);
  assert.equal(fromGroupEvent(event(roll({ phase: 'boom' }))), null);
  assert.equal(fromGroupEvent(event(roll({ roll: '' }))), null);
  assert.equal(fromGroupEvent(event(null)), null);
  assert.equal(fromGroupEvent({ kind: 'calldice', groupId: 'g' }), null);
});

test('the registry has the type and the room switch of the dice', () => {
  assert.equal(EVENT_TYPES.dice.screen, 'calldice');
  assert.ok(SWITCHES.includes('dice'));
  const bus = createBus();
  const got = [];
  bus.on('dice', (e) => got.push(e));
  assert.ok(dispatchGroupEvent(event(roll()), bus));
  assert.equal(got.length, 1);
  assert.equal(got[0].dice.roll, 'r1');
  const cfg = fromGroupEvent({ kind: 'callcfg', groupId: 'g', room: 'room', switches: { dice: false, nonsense: false } });
  assert.deepEqual(cfg.switches, { dice: false });
});

test('a roll is a card from its first event and a result is final', () => {
  let list = reduceRolls([], roll());
  assert.equal(list.length, 1);
  assert.equal(list[0].phase, 'open');
  list = reduceRolls(list, roll({ phase: 'close', parts: ['aa', 'bb'] }));
  assert.deepEqual(list[0].parts, ['aa', 'bb']);
  list = reduceRolls(list, roll({ phase: 'result', value: 17, verified: true, parts: ['aa', 'bb'] }));
  assert.equal(list[0].phase, 'result');
  assert.equal(list[0].value, 17);
  assert.ok(list[0].verified);
  // a later event does not take the result back, and a repeated result changes nothing
  assert.equal(reduceRolls(list, roll({ phase: 'void', reason: 'noreveal' })), list);
  assert.equal(reduceRolls(list, roll({ phase: 'result', value: 3, verified: false })), list);
  // another view of the roll is only a note on the result
  const noted = reduceRolls(list, roll({ phase: 'info', reason: 'lateview' }));
  assert.equal(noted[0].value, 17);
  assert.equal(noted[0].note, 'lateview');
  // a note about a roll that was never drawn draws nothing
  assert.deepEqual(reduceRolls([], roll({ phase: 'info' })), []);
});

test('at most two rolls are drawn at once, the oldest goes first', () => {
  assert.equal(MAX_ROLLS, 2);
  let list = [];
  for (const id of ['a', 'b', 'c']) list = reduceRolls(list, roll({ roll: id }));
  assert.deepEqual(list.map((c) => c.roll), ['b', 'c']);
  assert.deepEqual(dropRoll(list, 'b').map((c) => c.roll), ['c']);
});

test('a void roll shows why, and the accounts at fault stay what the node said', () => {
  const list = reduceRolls([], roll({ phase: 'void', reason: 'twoviews', atFault: ['bb'], reroll: 2 }));
  assert.equal(list[0].phase, 'void');
  assert.deepEqual(list[0].atFault, ['bb']);
  assert.equal(list[0].reroll, 2);
  for (const r of VOID_REASONS) assert.equal(reasonKey(r), `dice.void.${r}`);
  assert.equal(reasonKey('???'), 'dice.void.other');
});

test('a card is bounded: no more than 16 names, only strings', () => {
  const c = cardFrom(roll({ parts: Array.from({ length: 40 }, (_, i) => String(i)).concat([5, null]), atFault: [1, 'x'] }));
  assert.equal(c.parts.length, 16);
  assert.deepEqual(c.atFault, ['x']);
});

test('the coin has two faces and a die its number; nothing moves when motion is reduced', () => {
  assert.equal(coinFaceKey(1), 'dice.coin.heads');
  assert.equal(coinFaceKey(2), 'dice.coin.tails');
  assert.deepEqual(stillFace(2, 1), { kind: 'coin', side: 'heads' });
  assert.deepEqual(stillFace(2, 2), { kind: 'coin', side: 'tails' });
  assert.deepEqual(stillFace(20, 13), { kind: 'die', n: 13 });
  assert.ok(rollStill(true, false) && rollStill(false, true) && !rollStill(false, false));
  assert.ok(ROLL_MS <= 1500, 'the animation is at most 1.5 s');
  for (const n of [4, 6, 8, 10, 12, 20]) {
    for (let v = 1; v <= n; v++) {
      const f = rollFrames(n, v, 8);
      assert.equal(f.at(-1), v, 'the last frame is the result');
      assert.ok(f.every((x) => x >= 1 && x <= n));
    }
  }
});

test('a result stays longer than a failed roll, and every phase has a time', () => {
  for (const ph of ['open', 'close', 'result', 'void', 'uncheckable']) assert.ok(showFor({ phase: ph }) > 0);
  assert.ok(showFor({ phase: 'result' }) >= showFor({ phase: 'void' }));
});

test('every text of the dice exists in Russian and English, and Russian is in the neutral form', () => {
  for (const k of DICE_KEYS) {
    assert.ok(typeof dice.en[k] === 'string' && dice.en[k], `en ${k}`);
    assert.ok(typeof dice.ru[k] === 'string' && dice.ru[k], `ru ${k}`);
  }
  assert.deepEqual(Object.keys(dice.en).sort(), Object.keys(dice.ru).sort());
  assert.deepEqual(Object.keys(dice.en).sort(), [...DICE_KEYS].sort(), 'a key nobody lists is a key nobody tests');
  // the words of the spec: verified, not counted, who took part, re-roll
  assert.equal(dice.ru['dice.verified'], 'Проверено');
  assert.equal(dice.ru['dice.void'], 'Не засчитано');
  assert.ok(dice.ru['dice.reroll'].includes('{n}') && dice.en['dice.reroll'].includes('{n}'));
  assert.ok(dice.ru['dice.took'].includes('{names}') && dice.en['dice.took'].includes('{names}'));
  // the neutral form: the person is not addressed, as "ты" or "вы", and no past tense says "you rolled"
  for (const v of Object.values(dice.ru)) assert.ok(!/(^|[^а-яё])(ты|вы|тебе|вам|ваш\p{L}*|бросила?|вышла)([^а-яё]|$)/iu.test(v), v);
});
