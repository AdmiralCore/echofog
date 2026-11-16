import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import {
  STEPS, MAX_CLIP, barModel, planSeek, keyDelta, clipLengths, chunkPlan, windowText, behindText, sizeNote, clipRefusal, noteText, showBar,
} from '../src/lib/rewind.js';
import { fromGroupEvent, EVENT_TYPES } from '../src/lib/callevents.js';
import rw from '../src/lib/i18n/ns/rewind.js';

// MSG-REWIND-1b (docs/protocol/v2/rewind.md): the bar tells the real window, going back lands where the core says,
// a ban on clips takes the button away (and the core refuses without the button), nothing is drawn on a phone.

const read = (p) => (existsSync(new URL('../src/' + p, import.meta.url)) ? readFileSync(new URL('../src/' + p, import.meta.url), 'utf8') : '');
const t = (key, p = {}) => `${key}${p.n !== undefined ? ':' + p.n : ''}${p.s !== undefined ? ':' + p.s : ''}`;

const live = { supported: true, windowSeconds: 120, behindSeconds: 0, rewound: false, short: false, clipsAllowed: true, enabled: true, budgetMB: 200 };

test('the steps are 10 and 30 seconds and a clip is at most 30', () => {
  assert.deepEqual(STEPS, [10, 30]);
  assert.equal(MAX_CLIP, 30);
});

test('the bar model: live, behind, and the buttons the window allows', () => {
  const m = barModel(live, t);
  assert.equal(m.visible, true);
  assert.equal(m.live, true);
  assert.equal(m.back10, true);
  assert.equal(m.back30, true);
  assert.equal(m.clip, true);
  const behind = barModel({ ...live, rewound: true, behindSeconds: 12.4 }, t);
  assert.equal(behind.live, false);
  assert.equal(behind.position, 0.103, 'the marker sits at the real distance over the real window');
});

test('on 4K60 the window is short and the bar says so: −30 s is off, the window is shown as it is', () => {
  const m = barModel({ ...live, windowSeconds: 21 }, t);
  assert.equal(m.back10, true);
  assert.equal(m.back30, false, '30 s do not fit in 21 s');
  assert.equal(windowText(21, t), 'rewind.window.s:21');
  assert.equal(windowText(134, t), 'rewind.window.ms:2:14');
  const none = barModel({ ...live, windowSeconds: 3 }, t);
  assert.equal(none.back10, false);
  assert.equal(none.back30, false);
});

test('going back lands where the core says, and the bar shows the real distance, not the asked one', () => {
  assert.equal(behindText({ ...live, rewound: true, behindSeconds: 12.4 }, t), 'rewind.behind:12');
  assert.equal(behindText(live, t), 'rewind.live');
  // asked 10, the core went to the key picture 12 s back: the bar says 12
  const plan = planSeek(live, 10);
  assert.deepEqual(plan, { kind: 'back', back: 10 });
});

test('planSeek: back from live, further back, nearer live, and the edge of the window', () => {
  assert.deepEqual(planSeek(live, 10), { kind: 'back', back: 10 });
  assert.deepEqual(planSeek({ ...live, rewound: true, behindSeconds: 12 }, 10), { kind: 'back', back: 22 });
  assert.deepEqual(planSeek({ ...live, rewound: true, behindSeconds: 22 }, -10), { kind: 'back', back: 12 });
  assert.deepEqual(planSeek({ ...live, rewound: true, behindSeconds: 8 }, -10), { kind: 'live' }, 'forward past now is live');
  assert.deepEqual(planSeek({ ...live, windowSeconds: 25, rewound: true, behindSeconds: 20 }, 30), { kind: 'back', back: 25, short: true }, 'the edge of the window is the oldest second there is');
  assert.deepEqual(planSeek({ ...live, windowSeconds: 4 }, 10), { kind: 'none' }, 'a window of a few seconds has nowhere to go');
  assert.deepEqual(planSeek({ ...live, enabled: false }, 10), { kind: 'none' });
  assert.deepEqual(planSeek({ ...live, supported: false }, 10), { kind: 'none' });
  assert.deepEqual(planSeek(live, -10), { kind: 'none' }, 'forward from live is nothing');
});

test('arrow keys: left goes back 10 s, right forward 10 s; nothing in a field, nothing with a modifier, nothing unfocused', () => {
  const key = (k, extra = {}) => ({ key: k, target: { tagName: 'DIV' }, ctrlKey: false, altKey: false, metaKey: false, shiftKey: false, ...extra });
  assert.equal(keyDelta(key('ArrowLeft'), true), 10);
  assert.equal(keyDelta(key('ArrowRight'), true), -10);
  assert.equal(keyDelta(key('ArrowLeft'), false), 0, 'a tile that is not in focus does not take the keys');
  assert.equal(keyDelta(key('ArrowLeft', { target: { tagName: 'INPUT' } }), true), 0);
  assert.equal(keyDelta(key('ArrowLeft', { target: { tagName: 'TEXTAREA' } }), true), 0);
  assert.equal(keyDelta(key('ArrowLeft', { target: { tagName: 'DIV', isContentEditable: true } }), true), 0);
  assert.equal(keyDelta(key('ArrowLeft', { ctrlKey: true }), true), 0);
  assert.equal(keyDelta(key('a'), true), 0);
});

test('a ban on clips takes the button away; the window and going back stay', () => {
  const m = barModel({ ...live, clipsAllowed: false }, t);
  assert.equal(m.clip, false);
  assert.equal(m.back10, true);
  assert.equal(m.visible, true);
  assert.ok(m.noClipsNote, 'the bar says why there is no clip button');
  assert.equal(barModel(live, t).noClipsNote, '');
});

test('the refusal of an export is the core\'s, and the screen has a text for each', () => {
  assert.equal(clipRefusal('call: clips of this stream are not allowed', t), 'rewind.err.forbidden');
  assert.equal(clipRefusal('call: going back is switched off for that stream', t), 'rewind.err.off');
  assert.equal(clipRefusal('call: nothing is kept of that stream to go back to', t), 'rewind.err.empty');
  assert.equal(clipRefusal('call: that length is not allowed (a clip is 1 to 30 seconds)', t), 'rewind.err.length');
  assert.equal(clipRefusal('something else', t), 'rewind.err.other');
});

test('nothing is drawn where there is no buffer: a phone, a stream of our own, a tile that is not watched', () => {
  assert.equal(showBar({ supported: false }, { isOwn: false, watching: true, focused: true }), false);
  assert.equal(showBar(live, { isOwn: true, watching: true, focused: true }), false);
  assert.equal(showBar(live, { isOwn: false, watching: false, focused: true }), false);
  assert.equal(showBar(live, { isOwn: false, watching: true, focused: false }), false, 'only the main picture has the bar');
  assert.equal(showBar(live, { isOwn: false, watching: true, focused: true }), true);
  assert.equal(showBar({ ...live, enabled: false }, { isOwn: false, watching: true, focused: true }), false);
});

test('clip lengths are 10, 20 and 30 s, never longer than the window', () => {
  assert.deepEqual(clipLengths(120), [10, 20, 30]);
  assert.deepEqual(clipLengths(25), [10, 20]);
  assert.deepEqual(clipLengths(12), [10]);
  assert.deepEqual(clipLengths(5), []);
});

test('the preview reads the file in pieces of 4 MiB', () => {
  assert.deepEqual(chunkPlan(0), []);
  assert.deepEqual(chunkPlan(100), [0]);
  assert.deepEqual(chunkPlan(4 * 1024 * 1024), [0]);
  assert.deepEqual(chunkPlan(9 * 1024 * 1024), [0, 4 * 1024 * 1024, 8 * 1024 * 1024]);
});

test('the size of a clip is told in words, and a big one is said to be big', () => {
  assert.equal(sizeNote(3 * 1024 * 1024, t), 'rewind.size:3');
  assert.equal(sizeNote(90 * 1024 * 1024, t), 'rewind.sizeBig:90');
});

test('a clip note of the room names the stream and the length, nobody else', () => {
  const ev = fromGroupEvent({ kind: 'callclip', groupId: 'g1', room: 'r1', callId: 'c1', from: 'ab'.repeat(32), clipStream: 'screen_a', clipSeconds: 20 });
  assert.equal(ev.type, 'clip');
  assert.equal(ev.stream, 'screen_a');
  assert.equal(ev.seconds, 20);
  assert.equal(fromGroupEvent({ kind: 'callclip', groupId: 'g1', clipStream: '', clipSeconds: 20 }), null);
  assert.equal(fromGroupEvent({ kind: 'callclip', groupId: 'g1', clipStream: 'x', clipSeconds: 0 }), null);
  assert.equal(EVENT_TYPES.clip.screen, 'callclip');
  assert.equal(EVENT_TYPES.clip.switch, 'clip');
  assert.equal(noteText('Ann', 20, t), 'rewind.note:20:Ann');
});

test('the texts exist in ru and en; the ban text says it does not guard against screen recording; Russian is neutral', () => {
  const svelte = read('lib/components/call/RewindBar.svelte') + read('lib/components/call/ClipDialog.svelte') + read('lib/rewind.js');
  const keys = [...new Set([...svelte.matchAll(/rewind\.[A-Za-z.]+/g)].map((m) => m[0]))].filter((k) => !k.endsWith('.') && !k.endsWith('.js'));
  assert.ok(keys.length >= 12, `the bar uses its keys (${keys.length})`);
  for (const k of keys) {
    assert.ok(rw.en[k] !== undefined, `en misses ${k}`);
    assert.ok(rw.ru[k] !== undefined, `ru misses ${k}`);
  }
  assert.match(String(rw.en['rewind.noClips']), /screen/i);
  assert.match(String(rw.ru['rewind.noClips']), /записи экрана/);
  assert.match(String(rw.ru['rewind.voices']), /голос/);
  for (const k of Object.keys(rw.ru)) assert.doesNotMatch(JSON.stringify(rw.ru[k]), /(?:^|\s)(ты|тебя|тебе|твой)(?:\s|[.,!?"]|$)/i, k);
});

test('guard: no bare milliseconds or seconds in the files of this part; no literal curves', () => {
  const strip = (s) => s.replace(/\/\*[\s\S]*?\*\//g, '').replace(/<!--[\s\S]*?-->/g, '').replace(/^\s*\/\/.*$/gm, '');
  for (const f of ['lib/rewind.js', 'lib/components/call/RewindBar.svelte', 'lib/components/call/ClipDialog.svelte', 'lib/stores/rewind.js']) {
    const text = strip(read(f));
    assert.ok(text.length > 0, `${f} exists`);
    const bare = [...text.matchAll(/(?<![\w.#-])(\d*\.?\d+)\s*(ms|s)\b/g)].map((m) => m[0]);
    assert.deepEqual(bare, [], `${f} has bare times: ${bare.join(', ')}`);
    assert.doesNotMatch(text, /cubic-bezier\(|linear\(/, f);
  }
});

test('the screen: the bar is in the tile of the main picture, reduced motion is respected, and the tile of our own stream has none', () => {
  const tile = read('lib/components/call/StreamTile.svelte');
  assert.match(tile, /RewindBar/);
  const bar = read('lib/components/call/RewindBar.svelte');
  assert.match(bar, /reduced/);
  assert.match(bar, /keydown/);
  assert.doesNotMatch(bar, /App\.ExportStreamClip/, 'the export goes through the store, which asks the core');
});
