import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import chats from '../src/lib/i18n/ns/chats.js';

// The store keeps its view preferences in localStorage and Node has none. The set of shown burst
// keys is read while feed.js loads, so the stand-in goes in before the module is imported.
const storage = new Map();
globalThis.localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};
const {
  COMBO_N, COMBO_WINDOW_MS, comboOf, comboBursts, pastBurstKey, liveBurst, markBurstSeen, loadBurstSeen,
  makeReactionLimiter,
} = await import('../src/lib/stores/feed.js');

// Composed sequences are written as code points, so an editor cannot normalise them away.
const FAMILY = '\u{1F468}\u200D\u{1F469}\u200D\u{1F467}\u200D\u{1F466}'; // 👨‍👩‍👧‍👦
const FLAG = '\u{1F1F7}\u{1F1FA}'; // 🇷🇺
const FIST = '\u{1F44D}'; // 👍
const TONED = '\u{1F44D}\u{1F3FD}'; // 👍🏽
const HEART = '\u2764\uFE0F'; // ❤️ with the presentation selector
const HEART_FIRE = '\u2764\u{1F525}'; // ❤ and 🔥 side by side

// A message as the store keeps it: reactions carry the people and the time of each reaction.
const react = (emoji, pairs) => ({
  emoji,
  count: pairs.length,
  by: pairs.map(([who]) => who),
  at: pairs.map(([, at]) => at),
  mine: false,
});
const msg = (id, ...rs) => ({ id, deleted: false, reactions: rs });

test('the rule is five people in sixty seconds', () => {
  assert.equal(COMBO_N, 5);
  assert.equal(COMBO_WINDOW_MS, 60_000);
});

test('five people inside the window burst, and their key is the message and the emoji', () => {
  const m = msg('a'.repeat(32),
    react('🔥', [['p1', 0], ['p2', 8000], ['p3', 20000], ['p4', 41000], ['p5', 59000]]));
  const b = comboOf(m);
  assert.ok(b);
  assert.equal(b.key, 'a'.repeat(32) + '/🔥');
  assert.equal(b.emoji, '🔥');
  assert.deepEqual(b.by, ['p1', 'p2', 'p3', 'p4', 'p5']);
  assert.deepEqual(comboBursts([m]), [b]);
});

test('the same person pressing again never makes a fifth', () => {
  // four people, one of them pressed twice: the log keeps one register per person
  const m = msg('b'.repeat(32),
    react('👍', [['p1', 0], ['p2', 1000], ['p3', 2000], ['p4', 3000], ['p4', 4000]]));
  assert.equal(comboOf(m), null);
  // five people, one of them with a repeated entry, still five distinct
  const five = msg('c'.repeat(32),
    react('👍', [['p1', 0], ['p2', 1000], ['p3', 2000], ['p4', 3000], ['p4', 3500], ['p5', 4000]]));
  assert.equal(comboOf(five).by.length, 5);
  assert.equal(comboOf(five).by.filter((p) => p === 'p4').length, 1);
});

test('a message bursts exactly once, even when two reactions qualify', () => {
  const m = msg('d'.repeat(32),
    react('🔥', [['p1', 0], ['p2', 1000], ['p3', 2000], ['p4', 3000], ['p5', 4000]]),
    react('❤', [['p1', 0], ['p2', 1000], ['p3', 2000], ['p4', 3000], ['p6', 5000]]));
  const b = comboOf(m);
  assert.equal(b.emoji, '🔥', 'the fifth reaction of 🔥 came first');
  assert.equal(comboBursts([m]).length, 1);
  // equal fifth times are decided by the emoji code points, ascending
  const tie = msg('e'.repeat(32),
    react('❤', [['p1', 0], ['p2', 1000], ['p3', 2000], ['p4', 3000], ['p5', 4000]]),
    react('🔥', [['p1', 0], ['p2', 1000], ['p3', 2000], ['p4', 3000], ['p5', 4000]]));
  assert.equal(comboOf(tie).key, 'e'.repeat(32) + '/❤');
});

test('a second emoji on the same message bursts once, through its own key', () => {
  const id = 's'.repeat(32);
  const five = (emoji) => react(emoji, [['p1', 0], ['p2', 1000], ['p3', 2000], ['p4', 3000], ['p5', 4000]]);
  // the burst that stands is remembered under the message and the emoji
  const first = comboOf(msg(id, five('🔥')));
  assert.equal(first.key, id + '/🔥');
  const seen = new Set();
  assert.equal(markBurstSeen(first.key, seen), true);
  // the winning emoji is cleared and five people set another one: the second emoji bursts too
  const second = comboOf(msg(id, five('❤')));
  assert.equal(second.key, id + '/❤', 'another emoji is another key');
  assert.equal(markBurstSeen(second.key, seen), true, 'the second emoji bursts once');
  assert.equal(markBurstSeen(second.key, seen), false, 'and never a second time');
});

test('a tie is decided by code points, not by UTF-16 units', () => {
  // ❤️ and ❤🔥 differ at the second unit: the first half of 🔥 (0xD83D) sorts before the
  // presentation selector (0xFE0F) in UTF-16, while the code point 0xFE0F sorts before 0x1F525.
  // A plain string comparison would pick ❤🔥; the rule says ❤️.
  assert.ok(HEART_FIRE < HEART, 'a string comparison would pick ❤🔥');
  const id = 'q'.repeat(32);
  const tie = msg(id,
    react(HEART_FIRE, [['p1', 0], ['p2', 1000], ['p3', 2000], ['p4', 3000], ['p5', 4000]]),
    react(HEART, [['p1', 0], ['p2', 1000], ['p3', 2000], ['p4', 3000], ['p5', 4000]]));
  assert.equal(comboOf(tie).emoji, HEART);
  assert.equal(comboOf(tie).key, id + '/' + HEART, 'the winning sequence is kept whole');
});

test('opening a history plays nothing; a reaction after the open plays once', () => {
  storage.clear();
  const id = 'h'.repeat(32);
  const five = (emoji) => react(emoji, [['p1', 0], ['p2', 1000], ['p3', 2000], ['p4', 3000], ['p5', 4000]]);
  // the bubble appears on a message the loaded history already holds with a combo: that is the past
  const history = msg(id, five('🔥'));
  const past = pastBurstKey(history);
  assert.equal(past, id + '/🔥', 'the key the message already had when the bubble appeared');
  assert.equal(liveBurst(history, past), null, 'a loaded combo does not play');
  assert.equal(pastBurstKey(history), id + '/🔥');
  assert.equal(storage.get('echofog.comboSeen'), undefined, 'and nothing is marked as shown');
  // the message had four reactions when the chat opened and the fifth arrives afterwards
  const opened = msg(id, react('🔥', [['p1', 0], ['p2', 1000], ['p3', 2000], ['p4', 3000]]));
  assert.equal(pastBurstKey(opened), null, 'no combo when the bubble appeared');
  const live = liveBurst(msg(id, five('🔥')), pastBurstKey(opened));
  assert.equal(live.key, id + '/🔥', 'the burst that formed in front of the reader plays');
  const seen = new Set();
  assert.equal(markBurstSeen(live.key, seen), true, 'and it is shown once');
  assert.equal(markBurstSeen(live.key, seen), false, 'a redraw does not repeat it');
});

test('a composed emoji counts whole: a family, a flag and a toned hand', () => {
  const id = 'z'.repeat(32);
  const five = (emoji) => react(emoji, [['p1', 0], ['p2', 1000], ['p3', 2000], ['p4', 3000], ['p5', 4000]]);
  for (const emoji of [FAMILY, FLAG, TONED]) {
    const b = comboOf(msg(id, five(emoji)));
    assert.ok(b, 'five people make a burst');
    assert.equal(b.emoji, emoji, 'the sequence is kept as it was written');
    assert.equal(b.key, id + '/' + emoji);
    assert.equal(b.by.length, 5);
  }
  // 👍 and 👍🏽 are two reactions, not one: three and two are not five
  const split = msg(id,
    react(FIST, [['p1', 0], ['p2', 1000], ['p3', 2000]]),
    react(TONED, [['p1', 0], ['p2', 1000]]));
  assert.equal(comboOf(split), null);
  // one person pressing the family twice still counts once
  const twice = msg(id,
    react(FAMILY, [['p1', 0], ['p2', 1000], ['p3', 2000], ['p4', 3000], ['p4', 3500]]));
  assert.equal(comboOf(twice), null);
});

test('the window is exactly sixty seconds and is measured from the first of the five', () => {
  const near = msg('f'.repeat(32),
    react('🔥', [['p1', 0], ['p2', 15000], ['p3', 30000], ['p4', 45000], ['p5', 60000]]));
  assert.ok(comboOf(near), 'exactly 60 s still bursts');
  const late = msg('f'.repeat(32),
    react('🔥', [['p1', 0], ['p2', 15000], ['p3', 30000], ['p4', 45000], ['p5', 60001]]));
  assert.equal(comboOf(late), null, 'one millisecond over is too late');
  // a late sixth person does not move the message's one burst
  const sixth = msg('f'.repeat(32),
    react('🔥', [['p1', 0], ['p2', 8000], ['p3', 20000], ['p4', 41000], ['p5', 59000], ['p6', 61000]]));
  assert.deepEqual(comboOf(sixth).by, ['p1', 'p2', 'p3', 'p4', 'p5']);
});

test('two independent reads give the same set of bursts in any order', () => {
  const one = msg('1'.repeat(32), react('🔥', [['p1', 0], ['p2', 1000], ['p3', 2000], ['p4', 3000], ['p5', 4000]]));
  const two = msg('2'.repeat(32), react('👍', [['p1', 0], ['p2', 10000], ['p3', 20000], ['p4', 30000], ['p5', 40000]]));
  const three = msg('3'.repeat(32), react('🔥', [['p1', 0], ['p2', 1000], ['p3', 2000]]));
  const first = comboBursts([one, two, three]);
  const second = comboBursts([three, structuredClone(two), structuredClone(one)]);
  assert.deepEqual(second, first);
  assert.deepEqual(first.map((b) => b.id), ['1'.repeat(32), '2'.repeat(32)]);
});

test('a deleted message, an old core without times and a stale reaction never burst', () => {
  const deleted = { ...msg('4'.repeat(32), react('🔥', [['p1', 0], ['p2', 1], ['p3', 2], ['p4', 3], ['p5', 4]])), deleted: true };
  assert.equal(comboOf(deleted), null);
  // an older core sends counts and names but no times: ordinary reactions, no error, no burst
  const old = msg('5'.repeat(32), { emoji: '🔥', count: 5, by: ['p1', 'p2', 'p3', 'p4', 'p5'], mine: false });
  assert.equal(comboOf(old), null);
  assert.equal(comboBursts([old]).length, 0);
  assert.equal(old.reactions[0].count, 5, 'the reactions are still shown as they were');
  // a cleared reaction is not in the set; the log never leaves a hole in the times
  const cleared = msg('6'.repeat(32), { emoji: '🔥', count: 4, by: ['p1', 'p2', 'p3', 'p4'], at: [0, 1, 2, 3], mine: false });
  assert.equal(comboOf(cleared), null);
});

test('a burst is remembered once, through the key the bubble uses', () => {
  const seen = new Set();
  assert.equal(markBurstSeen('m/🔥', seen), true);
  assert.equal(markBurstSeen('m/🔥', seen), false, 'a re-read or a redraw does not repeat it');
  assert.equal(markBurstSeen('', seen), false, 'an empty key is never remembered');
  assert.deepEqual([...seen], ['m/🔥']);
  storage.clear();
});

test('the shown set forgets the oldest key past 500', () => {
  const seen = new Set();
  markBurstSeen('first', seen);
  for (let i = 0; i < 500; i++) markBurstSeen('k/' + i, seen);
  assert.equal(seen.size, 500, 'the set stays bounded');
  assert.equal(seen.has('first'), false, 'the oldest key is forgotten first');
  assert.equal(seen.has('k/499'), true, 'the newest key is kept');
  const kept = JSON.parse(storage.get('echofog.comboSeen'));
  assert.equal(kept.length, 500, 'the set on the device is bounded too');
  assert.equal(kept[kept.length - 1], 'k/499');
  storage.clear();
});

test('a shown set loaded from the device is capped and ignores junk', () => {
  const keys = [];
  for (let i = 0; i < 600; i++) keys.push('m/' + i);
  storage.set('echofog.comboSeen', JSON.stringify(keys));
  const loaded = loadBurstSeen();
  assert.equal(loaded.size, 500, 'a larger set is cut to the newest 500');
  assert.equal(loaded.has('m/0'), false, 'the oldest key is forgotten first');
  assert.equal(loaded.has('m/599'), true, 'the newest key is kept');
  storage.set('echofog.comboSeen', '[1,null,"m/7",{}]');
  assert.deepEqual([...loadBurstSeen()], ['m/7'], 'only keys');
  storage.set('echofog.comboSeen', 'not json');
  assert.equal(loadBurstSeen().size, 0, 'a broken value is no set');
  storage.clear();
});

test('the reaction frequency limit is 400 ms and 15 a minute', () => {
  const allow = makeReactionLimiter({ gapMs: 400, perMinute: 3 });
  assert.equal(allow(0), true);
  assert.equal(allow(200), false, 'too soon');
  assert.equal(allow(400), true);
  assert.equal(allow(800), true);
  assert.equal(allow(1200), false, 'three a minute is the cap');
  assert.equal(allow(2000), false, 'the cap does not reset before a minute');
  assert.equal(allow(60_500), true, 'the first three fell out of the minute');
  const slow = makeReactionLimiter({ gapMs: 400, perMinute: 15 });
  let n = 0;
  for (let t = 0; t < 60_000; t += 400) if (slow(t)) n++;
  assert.equal(n, 15, 'at most fifteen a minute');
});

test('a backward clock step neither wipes the window nor opens the gate', () => {
  const allow = makeReactionLimiter({ gapMs: 400, perMinute: 3 });
  assert.equal(allow(10_000), true);
  assert.equal(allow(9_000), false, 'one second back is still inside the 400 ms window');
  assert.equal(allow(9_400), false, 'a step back does not open the gate');
  assert.equal(allow(10_400), true, 'the gap is measured from the mark, not from the step');
  // the minute cap keeps its marks too: a step back is not a new minute
  const cap = makeReactionLimiter({ gapMs: 0, perMinute: 2 });
  assert.equal(cap(5_000), true);
  assert.equal(cap(5_100), true);
  assert.equal(cap(4_000), false, 'the two marks of the minute are still there');
  // a mark up to two seconds ahead is a small skew and is tolerated; a far one is not
  const skew = makeReactionLimiter({ gapMs: 400, perMinute: 15 });
  assert.equal(skew(2_000), true);
  assert.equal(skew(0), false, 'two seconds ahead is still the same window');
});

test('the bubble draws the burst over the chat and honours reduce motion', () => {
  const bubble = readFileSync(new URL('../src/lib/features/chat/MessageBubble.svelte', import.meta.url), 'utf8');
  assert.match(bubble, /combo-burst/, 'the overlay');
  assert.match(bubble, /pastBurstKey\(/, 'the combo the loaded history already had');
  assert.match(bubble, /liveBurst\(/, 'only a burst that formed after the bubble appeared');
  assert.match(bubble, /\{#if burst\}/, 'drawn while the burst is live');
  assert.match(bubble, /markBurstSeen\(b\.key\)/, 'through the key the device remembers');
  assert.match(bubble, /burst = null/, 'and taken away again');
  assert.match(bubble, /1800/, 'after 1,8 s');
  assert.match(bubble, /pointer-events: none/, 'it never blocks a press');
  assert.match(bubble, /prefers-reduced-motion: reduce/, 'the system setting');
  assert.match(bubble, /\.combo-burst\.still/, 'the user switch from MSG-FUN-1');
  assert.match(bubble, /chats\.comboBurst/, 'the words are translated');
});

test('the combo words are English and Russian, without promises', () => {
  for (const lang of ['en', 'ru']) {
    const d = chats[lang];
    for (const key of ['chats.combo', 'chats.comboBurst', 'chats.err.reactTooFast']) {
      assert.ok(d[key], `${lang} ${key}`);
      assert.doesNotMatch(d[key], /безопасн|защищ|secure|safe/i, `${lang} ${key}`);
    }
  }
  assert.match(chats.ru['chats.combo'], /[А-Яа-яЁё]/);
  assert.match(chats.ru['chats.err.reactTooFast'], /[А-Яа-яЁё]/);
});
