import { chatsSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  MAX_BYTES, MAX_SECONDS, MAX_SOUNDS, PER_PERSON_MS, MAX_AT_ONCE,
  soundFor, soundOk, newReactions, createGate, mayPlay,
} from '../src/lib/soundreact.js';
import sr from '../src/lib/i18n/ns/soundreact.js';

const read = (f) => readFileSync(new URL(`../src/${f}`, import.meta.url), 'utf8');

test('the limits are the ones of the spec', () => {
  assert.equal(MAX_BYTES, 48 * 1024);
  assert.equal(MAX_SECONDS, 2);
  assert.equal(MAX_SOUNDS, 24);
  assert.equal(PER_PERSON_MS, 2000);
  assert.equal(MAX_AT_ONCE, 3);
});

test('a sound is looked up by the reaction emoji; an emoji with no sound is an ordinary reaction', () => {
  const pack = [{ emoji: '🎉', audio: 'AAAA', durMs: 900 }, { emoji: '🔔', audio: 'BBBB', durMs: 400 }];
  assert.equal(soundFor(pack, '🎉').durMs, 900);
  assert.equal(soundFor(pack, '👍'), null);
  assert.equal(soundFor([], '🎉'), null);
  assert.equal(soundFor(null, '🎉'), null);
});

test('the player checks a sound again: size, length of the decoded sound, and a number of samples', () => {
  assert.equal(soundOk({ bytes: 6000, seconds: 1.2 }), true);
  assert.equal(soundOk({ bytes: 5 * 1024 * 1024, seconds: 1.2 }), false, '5 MB from a modified client');
  assert.equal(soundOk({ bytes: 6000, seconds: 30 }), false, '30 s from a modified client');
  assert.equal(soundOk({ bytes: 6000, seconds: 2.0 }), true);
  assert.equal(soundOk({ bytes: 6000, seconds: 2.01 }), false);
  assert.equal(soundOk({ bytes: MAX_BYTES + 1, seconds: 1 }), false);
  assert.equal(soundOk({ bytes: 0, seconds: 1 }), false);
  assert.equal(soundOk({ bytes: 6000, seconds: 0 }), false);
  assert.equal(soundOk({ bytes: 6000, seconds: NaN }), false, 'a file that did not decode');
  assert.equal(soundOk(null), false);
});

test('only a reaction that is new since the last look plays; history and cleared ones do not', () => {
  const before = [{ emoji: '🎉', by: ['a'] }];
  const after = [{ emoji: '🎉', by: ['a', 'b'] }, { emoji: '🔔', by: ['c'] }];
  assert.deepEqual(newReactions(before, after, 'me'), [{ emoji: '🎉', by: 'b' }, { emoji: '🔔', by: 'c' }]);
  assert.deepEqual(newReactions(after, before, 'me'), [], 'a cleared reaction does not play');
  assert.deepEqual(newReactions(null, after, 'me'), [], 'the first load is history: nothing plays');
  assert.deepEqual(newReactions(after, after, 'me'), []);
});

test('the receiver admits one sound in 2 s from one person, whatever the sender sends', () => {
  const g = createGate();
  const t0 = 1_000_000;
  assert.ok(g.admit('mallory', t0));
  g.done('mallory');
  // a modified client reacts ten times as fast as allowed: only the first one in each window is heard
  let heard = 1;
  for (let i = 1; i < 100; i++) {
    const t = t0 + i * 20; // 50 reactions a second for two seconds
    if (g.admit('mallory', t)) { heard++; g.done('mallory'); }
  }
  assert.equal(heard, 1, 'one in the first 2 s');
  assert.ok(g.admit('mallory', t0 + PER_PERSON_MS));
});

test('at most three sounds play at once, the rest are silent; a finished sound frees its place', () => {
  const g = createGate();
  const t = 5_000_000;
  const ids = [];
  for (const p of ['a', 'b', 'c', 'd', 'e']) {
    const id = g.admit(p, t);
    if (id) ids.push([p, id]);
  }
  assert.equal(ids.length, 3, 'three admitted, two silent');
  assert.equal(g.playing(), 3);
  g.done(ids[0][0], ids[0][1]);
  assert.equal(g.playing(), 2);
  assert.ok(g.admit('f', t + 10));
  assert.equal(g.playing(), 3);
});

test('a sound plays only when the switches, the window and the mode allow it', () => {
  const ok = { all: true, reactions: true, visible: true, focused: true, dnd: false };
  assert.equal(mayPlay(ok), true);
  assert.equal(mayPlay({ ...ok, all: false }), false, 'the general sound switch is off');
  assert.equal(mayPlay({ ...ok, reactions: false }), false, 'the switch of reaction sounds is off');
  assert.equal(mayPlay({ ...ok, visible: false }), false, 'a hidden tab');
  assert.equal(mayPlay({ ...ok, focused: false }), false, 'a window without focus');
  assert.equal(mayPlay({ ...ok, dnd: true }), false, 'do not disturb');
  assert.equal(mayPlay({}), false);
});

test('the texts exist in ru and en and Russian is neutral', () => {
  const keys = [...new Set([...read('lib/soundreact.js').matchAll(/soundreact\.[A-Za-z.]+/g)].map((m) => m[0]))].filter((k) => !k.endsWith('.') && !k.endsWith('.js'));
  assert.ok(keys.length >= 4, `keys used: ${keys.length}`);
  for (const k of ['soundreact.setting', 'soundreact.settingHint', 'soundreact.pack', 'soundreact.packHint', ...keys]) {
    assert.ok(sr.en[k] !== undefined, `en misses ${k}`);
    assert.ok(sr.ru[k] !== undefined, `ru misses ${k}`);
  }
  for (const k of Object.keys(sr.ru)) assert.doesNotMatch(String(sr.ru[k]), /(?:^|\s)(ты|тебя|тебе|твой|ваш)(?:\s|[.,!?"]|$)/i, k);
});

test('the reaction itself is not changed: the store sends the same reaction as before', () => {
  const chats = chatsSource();
  assert.match(chats, /App\.ChatReact\(ref, id, emoji, on\)/, 'the call of a reaction is the old one');
  assert.doesNotMatch(chats, /soundreact/, 'the chat store knows nothing about sounds');
});

test('guard: no bare milliseconds in the new module; the player does not own a clock of its own', () => {
  const strip = (s) => s.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');
  const text = strip(read('lib/soundreact.js'));
  assert.ok(text.length > 0);
  assert.doesNotMatch(text, /Date\.now\(\)/, 'the time is given to the gate by the caller');
});
