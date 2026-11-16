import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import { cardOf, cardFileName, CARD_W, CARD_H, ITEMS, itemsOf, periodKeys, periodLabel, addVoice, minutesFor, VOICE_CAP_MS } from '../src/lib/wrapped.js';
import wr from '../src/lib/i18n/ns/wrapped.js';

// MSG-WRAPPED-1 (docs/protocol/v2/wrapped.md): the card has a whitelist of fields; nobody is named; "hide me"
// leaves me out; voice time is this device's own and is never shown to anybody else.

const read = (p) => (existsSync(new URL('../src/' + p, import.meta.url)) ? readFileSync(new URL('../src/' + p, import.meta.url), 'utf8') : '');
const t = (key, p = {}) => `${key}${p.n !== undefined ? ':' + p.n : ''}`;

// What the core hands over, plus every private thing a log could carry: none of it may reach a card.
const result = {
  period: '2026-03', messages: 1240,
  chatty: { value: 412, mine: true }, night: { value: 57, mine: false },
  meme: { reactions: 31, emoji: '🔥' }, combo: { value: 8, mine: false },
  author: 'deadbeef'.repeat(8), peer: 'cafe'.repeat(16), groupName: 'Secret Space', conv: 'c0ffee', text: 'the text of a message', file: 'passport.pdf',
};

test('a card has only the whitelisted fields and nothing private', () => {
  for (const item of ITEMS) {
    const c = cardOf(item, result, 95, t, 'March 2026');
    assert.deepEqual(Object.keys(c).sort(), ['emoji', 'footer', 'item', 'line', 'mine', 'period', 'title', 'value'], item);
    const text = JSON.stringify(c);
    for (const bad of ['deadbeef', 'cafecafe', 'Secret', 'c0ffee', 'the text', 'passport']) assert.ok(!text.includes(bad), `${item} carries ${bad}`);
    assert.equal(typeof c.value, 'number');
    assert.equal(c.period, 'March 2026');
  }
});

test('only the meme card carries an emoji, and only a short one', () => {
  assert.equal(cardOf('meme', result, 0, t, 'x').emoji, '🔥');
  for (const item of ITEMS.filter((i) => i !== 'meme')) assert.equal(cardOf(item, result, 0, t, 'x').emoji, '', item);
  const long = { ...result, meme: { reactions: 3, emoji: 'x'.repeat(40) } };
  assert.equal(cardOf('meme', long, 0, t, 'x').emoji, '');
});

test('"this is you" is drawn only when the core says the item is mine, and never with the switch on', () => {
  assert.equal(cardOf('chatty', result, 0, t, 'x').mine, true);
  assert.equal(cardOf('night', result, 0, t, 'x').mine, false);
  assert.equal(cardOf('chatty', { ...result, hidden: true }, 0, t, 'x').mine, false);
});

test('the picture is 9:16 and its file name names the product, never a person', () => {
  assert.equal(CARD_W, 1080);
  assert.equal(CARD_H, 1920);
  assert.equal(CARD_W * 16, CARD_H * 9);
  assert.equal(cardFileName(), 'echofog-wrapped.png');
});

test('the items of the screen: no item without a value, voice only with this device\'s minutes, nothing mine when hidden', () => {
  const shown = itemsOf(result, 95, false);
  assert.deepEqual(shown.map((i) => i.id), ['total', 'chatty', 'meme', 'night', 'combo', 'voice']);
  assert.equal(shown.find((i) => i.id === 'voice').value, 95);
  const empty = itemsOf({ period: '2026-03', messages: 0, chatty: { value: 0 }, night: { value: 0 }, meme: { reactions: 0 }, combo: { value: 0 } }, 0, false);
  assert.deepEqual(empty.map((i) => i.id), [], 'a quiet month has nothing to show');
  const hidden = itemsOf({ ...result, hidden: true }, 95, true);
  assert.ok(!hidden.some((i) => i.id === 'voice'), 'voice is not returned with the switch on');
  assert.ok(hidden.every((i) => !i.mine));
});

test('the periods offered: the last 24 months and 3 years, newest first, UTC', () => {
  const ks = periodKeys(Date.UTC(2026, 2, 15));
  assert.equal(ks.filter((k) => k.length === 7).length, 24);
  assert.equal(ks.filter((k) => k.length === 4).length, 3);
  assert.equal(ks[0], '2026-03');
  assert.equal(ks[23], '2024-04');
  assert.deepEqual(ks.filter((k) => k.length === 4), ['2026', '2025', '2024']);
  assert.equal(periodLabel('2026-03', 'en'), 'March 2026');
  assert.equal(periodLabel('2026', 'en'), '2026');
});

test('voice time is the device\'s own: it adds up by month, splits at the month boundary and is capped', () => {
  let m = {};
  m = addVoice(m, 'g1', Date.UTC(2026, 2, 31, 23, 30), Date.UTC(2026, 3, 1, 0, 30));
  assert.equal(minutesFor(m, 'g1', '2026-03'), 30);
  assert.equal(minutesFor(m, 'g1', '2026-04'), 30);
  assert.equal(minutesFor(m, 'g1', '2026'), 60);
  assert.equal(minutesFor(m, 'g2', '2026'), 0, 'another group has none');
  m = addVoice(m, 'g1', 1_000_000, 1_000_000 + 40 * 3600_000);
  const may = Object.values(m).reduce((a, b) => a + b, 0);
  assert.ok(may <= 2 * 3600_000 + VOICE_CAP_MS, 'one session counts at most a day');
  assert.deepEqual(addVoice({}, 'g1', 5, 5), {}, 'no time, no entry');
  assert.deepEqual(addVoice({}, '', 0, 9_000_000), {}, 'a call outside a group has no recap');
});

test('the texts exist in ru and en, and the Russian is in a neutral form', () => {
  const svelte = read('lib/features/chat/Wrapped.svelte');
  const keys = [...new Set([...svelte.matchAll(/wrapped\.[A-Za-z.]+/g)].map((m) => m[0]))].filter((k) => !k.endsWith('.') && !k.endsWith('.js'));
  assert.ok(keys.length >= 8, 'the screen uses its keys');
  for (const k of keys) {
    assert.ok(wr.en[k], `en misses ${k}`);
    assert.ok(wr.ru[k], `ru misses ${k}`);
  }
  for (const k of Object.keys(wr.ru)) assert.doesNotMatch(JSON.stringify(wr.ru[k]), /(?:^|\s)(ты|тебя|тебе|твой)(?:\s|[.,!?]|$)/i, k);
  assert.ok(wr.en['settings.wrappedTitle'] && wr.ru['settings.wrappedTitle']);
});

test('the screen: no names, no confetti, a still variant, and the settings carry the switch', () => {
  const s = read('lib/features/chat/Wrapped.svelte');
  assert.ok(s.length > 0, 'Wrapped.svelte exists');
  assert.doesNotMatch(s, /confetti/i);
  assert.match(s, /reduced/);
  assert.doesNotMatch(s, /peerName|nameOf|\.author|\.peer\b/);
  assert.match(read('lib/views/Settings.svelte'), /wrappedHidden|setWrappedHidden/);
});

test('the entry is in the group panel, and the recording of voice time does not touch the call store', () => {
  assert.match(read('lib/features/chat/ChatInfo.svelte'), /Wrapped\.svelte/);
  const v = read('lib/wrappedVoice.js');
  assert.ok(v.length > 0);
  assert.match(v, /callState/);
  assert.match(read('main.js'), /wrappedVoice\.js/);
});
