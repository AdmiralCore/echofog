import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';

// The player of the sounds of reactions (stores/soundreact.js) on fake AudioContext, App and document: the wiring of the
// switches, the window, the muted chat, the history, the gate and the second check after decoding. Chats and session are
// stand-ins (test/hooks.mjs).
const sources = [];
let decodeCalls = 0;
globalThis.window = { go: { main: { App: { ChatSounds: async (c) => PACKS[c.id] || [] } } } };
globalThis.localStorage = { getItem() { return null; }, setItem() {} };
globalThis.document = { visibilityState: 'visible', hasFocus: () => true };
const PACKS = {};
// the first byte of a fake file says how long it decodes to (tenths of a second)
globalThis.AudioContext = class {
  state = 'running';
  destination = {};
  async decodeAudioData(buf) { decodeCalls++; return { duration: new Uint8Array(buf)[0] / 10 }; }
  createGain() { return { gain: {}, connect(x) { return x; } }; }
  createBufferSource() {
    const s = { started: 0, connect(x) { return x; }, start() { this.started++; } };
    sources.push(s);
    return s;
  }
  async resume() {}
};

const { playReaction, bindReactionSounds, reactionSoundSettings } = await import('../src/lib/stores/soundreact.js');
const { soundSettings } = await import('../src/lib/sounds.js');
const { messages, activeId, muted } = await import('./soundreact-chats-stub.mjs');

const file = (tenths, pad = 0) => Buffer.from([tenths, 1, 2, 3, ...new Array(pad).fill(7)]).toString('base64');
const pack = (audio, emoji = '🎉') => [{ emoji, audio, durMs: 900 }];
const tick = () => new Promise((r) => setTimeout(r, 15));
let clock = 1_000_000;
let n = 0;
const group = () => `grp${++n}`;
const base = () => ({ now: (clock += 100_000), chatId: 'g:x' });

beforeEach(() => {
  sources.length = 0;
  soundSettings.set({ enabled: true, volume: 0.5 });
  reactionSoundSettings.set({ reactions: true });
  muted.set(new Set());
  document.visibilityState = 'visible';
  document.hasFocus = () => true;
});
afterEach(() => { for (const s of sources) s.onended?.(); });

test('a reaction with a sound in the set plays it; the volume is the user\'s', async () => {
  const g = group();
  PACKS[g] = pack(file(9));
  assert.equal(await playReaction(g, '🎉', 'bob', base()), true);
  assert.equal(sources.length, 1);
  assert.equal(sources[0].started, 1);
  assert.equal(await playReaction(g, '👍', 'bob', base()), false, 'an emoji with no sound is an ordinary reaction');
});

test('the general sound switch silences the reactions', async () => {
  const g = group();
  PACKS[g] = pack(file(9));
  soundSettings.set({ enabled: false, volume: 0.5 });
  assert.equal(await playReaction(g, '🎉', 'bob', base()), false);
  assert.equal(sources.length, 0);
});

test('the switch of the sounds of reactions silences them while the general one is on', async () => {
  const g = group();
  PACKS[g] = pack(file(9));
  reactionSoundSettings.set({ reactions: false });
  assert.equal(await playReaction(g, '🎉', 'bob', base()), false);
  assert.equal(sources.length, 0);
});

test('a hidden window, a window without focus and a muted chat are silent', async () => {
  const g = group();
  PACKS[g] = pack(file(9));
  document.visibilityState = 'hidden';
  assert.equal(await playReaction(g, '🎉', 'a', base()), false, 'hidden');
  document.visibilityState = 'visible';
  document.hasFocus = () => false;
  assert.equal(await playReaction(g, '🎉', 'b', base()), false, 'no focus');
  document.hasFocus = () => true;
  muted.set(new Set(['g:x']));
  assert.equal(await playReaction(g, '🎉', 'c', base()), false, 'muted chat');
  assert.equal(sources.length, 0);
  muted.set(new Set(['g:other']));
  assert.equal(await playReaction(g, '🎉', 'd', base()), true, 'another chat muted: this one plays');
});

test('the gate: one sound in 2 s from one person, at most 3 at once', async () => {
  const g = group();
  PACKS[g] = pack(file(9));
  const now = (clock += 100_000);
  assert.equal(await playReaction(g, '🎉', 'amy', { now, chatId: 'g:x' }), true);
  assert.equal(await playReaction(g, '🎉', 'amy', { now: now + 1500, chatId: 'g:x' }), false, 'the same person again in 1.5 s');
  assert.equal(await playReaction(g, '🎉', 'amy', { now: now + 2500, chatId: 'g:x' }), true, 'after 2 s');
  assert.equal(await playReaction(g, '🎉', 'ben', { now: now + 2600, chatId: 'g:x' }), true);
  assert.equal(await playReaction(g, '🎉', 'cat', { now: now + 2700, chatId: 'g:x' }), false, 'a fourth at once');
  assert.equal(sources.length, 3);
  sources[0].onended();
  assert.equal(await playReaction(g, '🎉', 'cat', { now: now + 2800, chatId: 'g:x' }), true, 'a place freed');
});

test('a file that decodes to 30 s or is too big is not played, and does not hold a place of the gate', async () => {
  const g = group();
  PACKS[g] = pack(file(250, 5)); // 25 s once decoded, small file from a modified client
  assert.equal(await playReaction(g, '🎉', 'u1', base()), false, '25 s');
  const big = group();
  PACKS[big] = pack(file(9, 70_000)); // more than 48 KiB
  const before = decodeCalls;
  assert.equal(await playReaction(big, '🎉', 'u2', base()), false, 'too big');
  assert.equal(decodeCalls, before, 'a file over the size is not even decoded');
  assert.equal(sources.length, 0);
  const ok = group();
  PACKS[ok] = pack(file(9));
  const now = (clock += 100_000);
  for (const who of ['u1', 'u1b', 'u1c', 'u1d']) {
    assert.equal(await playReaction(g, '🎉', who, { now, chatId: 'g:x' }), false);
  }
  assert.equal(await playReaction(ok, '🎉', 'u3', { now: now + 10, chatId: 'g:x' }), true, 'refused sounds took no place');
  assert.equal(await playReaction(ok, '🎉', 'u4', { now: now + 20, chatId: 'g:x' }), true);
  assert.equal(await playReaction(ok, '🎉', 'u5', { now: now + 30, chatId: 'g:x' }), true);
});

const msg = (id, reactions = []) => ({ id, reactions });
const r = (emoji, ...by) => ({ emoji, by });

test('opening a chat is history: nothing plays; a reaction that comes later plays', async () => {
  const g = group();
  PACKS[g] = pack(file(9));
  messages.set([]);
  activeId.set('');
  const stop = bindReactionSounds();
  try {
    activeId.set(`g:${g}`);
    messages.set([msg('m1', [r('🎉', 'bob')]), msg('m2')]);
    await tick();
    assert.equal(sources.length, 0, 'the history of a chat does not sound');
    messages.set([msg('m1', [r('🎉', 'bob')]), msg('m2', [r('🎉', 'cy')])]);
    await tick();
    assert.equal(sources.length, 1, 'a new reaction sounds');
    messages.set([msg('m1', [r('🎉', 'bob')]), msg('m2', [r('🎉', 'cy')]), msg('m3', [r('🎉', 'dee')])]);
    await tick();
    assert.equal(sources.length, 1, 'a message that came in with its reactions is not a new reaction'
);
  } finally {
    stop();
  }
});

test('a chat that is not a group, and a switch to another chat, play nothing from the old messages', async () => {
  const g = group();
  PACKS[g] = pack(file(9));
  messages.set([]);
  const stop = bindReactionSounds();
  try {
    activeId.set('c:someone');
    messages.set([msg('a')]);
    messages.set([msg('a', [r('🎉', 'bob')])]);
    await tick();
    assert.equal(sources.length, 0, 'a private chat has no set');
    activeId.set(`g:${g}`);
    messages.set([msg('z', [r('🎉', 'eve')])]);
    await tick();
    assert.equal(sources.length, 0, 'the first look at the other chat is its history');
  } finally {
    stop();
  }
});

test('the gate remembers a bounded number of people: a stream of new names does not grow it', async () => {
  const { createGate } = await import('../src/lib/soundreact.js');
  const gate = createGate({ atOnce: 100000 });
  let admitted = 0;
  for (let i = 0; i < 400; i++) if (gate.admit(`p${i}`, 1000)) admitted++;
  assert.equal(admitted, 256, 'no more than 256 people within the 2 s window');
  assert.equal(gate.admit('late', 1000 + 2500) > 0, true, 'names older than 2 s are forgotten and make room');
});
