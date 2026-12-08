import { chatsSource } from './source.mjs';
import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { installDom, fakeClock, mount, unmountAll, all, byTag, byClass, flush } from './ui-harness.mjs';
import { moduleOf } from './hide-stubs.mjs';

// E29-VOICE-1: hold the microphone to record, let go to send, slide away to cancel; the bubble plays the clip.

installDom();
document.createEvent = () => ({ initCustomEvent(type, _b, _c, detail) { this.type = type; this.detail = detail; } });
const clock = fakeClock();
const intervals = new Map();
let iv = 0;
globalThis.setInterval = (fn, ms) => { intervals.set(++iv, fn); return iv; };
globalThis.clearInterval = (id) => intervals.delete(id);

// ---- the browser's microphone, recorder and player ------------------------------------------------------------------
const mic = { refuse: null, stopped: 0, asked: [], recorders: [] };
class FakeRecorder {
  static isTypeSupported(t) { return t === 'audio/webm;codecs=opus'; }
  constructor(stream, options) { this.stream = stream; this.options = options; this.state = 'inactive'; mic.recorders.push(this); }
  start() { this.state = 'recording'; }
  stop() {
    this.state = 'inactive';
    queueMicrotask(() => { this.ondataavailable?.({ data: new Blob([new Uint8Array([26, 69, 223, 163])]) }); this.onstop?.(); });
  }
}
class FakeContext {
  createMediaStreamSource() { return { connect() {} }; }
  createAnalyser() { return { fftSize: 0, getByteTimeDomainData: (a) => { a.fill(128); a[0] = 192; } }; }
  createMediaStreamDestination() { return { stream: { mono: true } }; }
  resume() { return Promise.resolve(); }
  close() { return Promise.resolve(); }
}
Object.defineProperty(globalThis, 'navigator', {
  configurable: true,
  value: { mediaDevices: { getUserMedia: async (c) => { mic.asked.push(c); if (mic.refuse) throw mic.refuse; return { getTracks: () => [{ stop: () => mic.stopped++ }] }; } } },
});
globalThis.MediaRecorder = FakeRecorder;
globalThis.AudioContext = FakeContext;
const players = [];
globalThis.Audio = class { constructor(src) { this.src = src; this.currentTime = 0; this.paused = true; players.push(this); } play() { this.paused = false; return Promise.resolve(); } pause() { this.paused = true; } };
URL.createObjectURL = () => 'blob:clip';
URL.revokeObjectURL = () => {};

const { writable } = await import('./svelte-store-stub.mjs');
const voice = await import('../src/lib/voice.js');
const sent = [];
const clips = [];
let clipAnswers = [];
const stubs = {
  '../../voice.js': voice,
  '../../stores/chats.js': { openChatId: () => 'd:x', sendVoice: async (r) => { sent.push(r); return true; }, voiceClip: async (...a) => { clips.push(a); return clipAnswers.shift() || { audio: btoa('OggS') }; } },
  '../../i18n/index.js': { t: writable((k) => k), tr: (k) => k },
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});
const { default: VoiceButton } = await import('../src/lib/features/chat/VoiceButton.svelte');
const { default: VoiceNote } = await import('../src/lib/features/chat/VoiceNote.svelte');

// a Blob is read over a real turn of the loop (setImmediate is not faked)
const settle = async () => { for (let i = 0; i < 5; i++) await new Promise((r) => setImmediate(r)); flush(); };
afterEach(() => { unmountAll(); sent.length = 0; clips.length = 0; clipAnswers = []; players.length = 0; mic.refuse = null; mic.stopped = 0; mic.recorders.length = 0; intervals.clear(); clock.advance(400000); });

const text = (n) => (n.nodeType === 3 ? n.data : n.childNodes.map(text).join(''));
function button(props = {}) {
  const view = mount(VoiceButton, props);
  const b = byTag(view.target, 'button')[0];
  b.setPointerCapture = () => {};
  const fire = async (name, e = {}) => { for (const f of [...(b.handlers[name] || [])]) f.call(b, { button: 0, pointerId: 1, clientX: 500, currentTarget: b, preventDefault() {}, stopPropagation() {}, ...e }); await settle(); };
  return { view, b, fire, shown: () => text(view.target) };
}
const tick = (ms) => { for (let t = 0; t < ms; t += 20) { for (const f of intervals.values()) f(); clock.advance(20); } };

test('hold and let go: the recording is sent with its loudness, mono, and the microphone is freed', async () => {
  const { fire, shown } = button({ replyTo: 'r1', threadRoot: 't1' });
  await fire('pointerdown');
  assert.equal(mic.asked.length, 1);
  assert.equal(mic.recorders[0].state, 'recording');
  assert.deepEqual(mic.recorders[0].stream, { mono: true });
  tick(1200);
  await settle();
  assert.match(shown(), /0:01/);
  await fire('pointerup');
  assert.equal(sent.length, 1);
  assert.equal(sent[0].audio, btoa('\x1a\x45\xdf\xa3'));
  assert.equal(sent[0].chat, 'd:x');
  assert.equal(sent[0].replyTo, 'r1');
  assert.equal(sent[0].thread, 't1');
  assert.ok(atob(sent[0].levels).length >= 50 && atob(sent[0].levels).charCodeAt(0) === 128, 'a level per 20 ms');
  assert.equal(mic.stopped, 1);
});

test('slide away and let go: nothing is sent', async () => {
  const { fire, shown } = button();
  await fire('pointerdown');
  tick(1500);
  await fire('pointermove', { clientX: 380 });
  assert.match(shown(), /chats\.voice\.release/);
  await fire('pointerup', { clientX: 380 });
  assert.equal(sent.length, 0);
  assert.equal(mic.stopped, 1);
  // sliding back before letting go keeps the recording
  await fire('pointerdown');
  tick(1500);
  await fire('pointermove', { clientX: 380 });
  await fire('pointermove', { clientX: 495 });
  await fire('pointerup', { clientX: 495 });
  assert.equal(sent.length, 1);
});

test('a lost pointer, Escape and a mere click send nothing', async () => {
  const { fire, shown } = button();
  await fire('pointerdown');
  tick(1500);
  await fire('pointercancel');
  await fire('pointerdown');
  tick(1500);
  await fire('keydown', { key: 'Escape' });
  await fire('pointerup');
  await fire('pointerdown');
  tick(100);
  await fire('pointerup');
  // the order of a real release: the capture is lost after the pointer is up, and that changes nothing
  await fire('lostpointercapture');
  assert.equal(sent.length, 0);
  assert.match(shown(), /chats\.voice\.short/);
  assert.equal(mic.stopped, 3);
});

test('a press whose release never comes (the permission prompt takes the pointer) records nothing', async () => {
  const { fire } = button();
  await fire('pointerdown');
  tick(1500);
  await fire('lostpointercapture');
  assert.equal(mic.recorders[0].state, 'inactive');
  assert.equal(mic.stopped, 1);
  assert.equal(sent.length, 0);
});

// the core refuses anything longer than five minutes, and one Opus frame more than that is 300.06 s: the window ends
// the recording a second early, so a recording at the limit is never lost
test('a recording at the limit ends at 299 s and is sent, once; holding on to 300.06 s loses nothing', async () => {
  const { fire } = button();
  await fire('pointerdown');
  clock.advance(298900);
  await settle();
  assert.equal(sent.length, 0);
  clock.advance(100);
  await settle();
  assert.equal(sent.length, 1, 'sent by itself at 299 s');
  assert.equal(mic.recorders[0].state, 'inactive');
  clock.advance(1060);
  await fire('pointerup');
  assert.equal(sent.length, 1);
});

test('a refused microphone is said in words', async () => {
  mic.refuse = Object.assign(new Error('no'), { name: 'NotAllowedError' });
  const { fire, shown } = button();
  await fire('pointerdown');
  assert.match(shown(), /chats\.voice\.denied/);
  await fire('pointerup');
  assert.equal(sent.length, 0);
  assert.equal(voice.micError({ name: 'NotFoundError' }), 'chats.voice.nomic');
  assert.equal(voice.micError({ name: 'NotSupportedError' }), 'chats.voice.unsupported');
});

const meta = JSON.stringify({ voice: { fid: 'ab'.repeat(16), dur: 12400, wave: Array.from({ length: 48 }, (_, i) => i * 5) } });
const direct = { id: 'd:x', kind: 'direct', ref: { kind: 'dm', id: 'x' } };

test('what is a voice message', () => {
  assert.equal(voice.parseVoice({ meta }).dur, 12400);
  assert.ok(voice.parseVoice({ meta: '{"voice":{"dur":1000,"wave":[1]}}', file: { name: 'voice.ogg', mime: 'audio/ogg' } }));
  assert.equal(voice.parseVoice({ meta: '{"voice":{"dur":1000,"wave":[1]}}' }), null, 'names no clip');
  assert.equal(voice.parseVoice({ meta, file: { name: 'a.zip', mime: 'application/zip' } }), null);
  assert.equal(voice.parseVoice({ meta, deleted: true }), null);
  assert.equal(voice.parseVoice({ meta: '{"voice":{"dur":999999999}}' }), null);
  assert.equal(voice.parseVoice({ meta: 'x{"voice"' }), null);
  assert.equal(voice.clockText(12400), '0:12');
  assert.equal(voice.clockText(300000), '5:00');
});

test('the bubble asks for the audio only when played, waits while it comes, and seeks', async () => {
  clipAnswers = [{ fetching: true }, { audio: btoa('OggS') }];
  const view = mount(VoiceNote, { m: { id: 'm1', meta, channel: '' }, conv: direct });
  await settle();
  assert.equal(clips.length, 0, 'nothing is asked for until played');
  assert.match(text(view.target), /0:12/);
  assert.equal(byClass(view.target, 'bar').length, 48);
  const play = byTag(view.target, 'button')[0];
  for (const f of play.handlers.click) f.call(play, { preventDefault() {}, stopPropagation() {} });
  await settle();
  assert.equal(clips.length, 1);
  assert.equal(players.length, 0);
  clock.advance(1000);
  await settle();
  assert.equal(clips.length, 2);
  assert.equal(players.length, 1);
  assert.equal(players[0].paused, false);
  const wave = byClass(view.target, 'wave')[0];
  wave.getBoundingClientRect = () => ({ left: 100, width: 200 });
  for (const f of wave.handlers.click) f.call(wave, { clientX: 200, currentTarget: wave, preventDefault() {}, stopPropagation() {} });
  await settle();
  assert.ok(Math.abs(players[0].currentTime - 6.2) < 0.01, String(players[0].currentTime));
});

test('a clip that failed to come says so and offers to try again', async () => {
  clipAnswers = [{ failed: true }, { audio: btoa('OggS') }];
  const view = mount(VoiceNote, { m: { id: 'm1', meta, channel: '' }, conv: direct });
  const click = async (b) => { for (const f of b.handlers.click) f.call(b, { preventDefault() {}, stopPropagation() {} }); await settle(); };
  await click(byTag(view.target, 'button')[0]);
  assert.match(text(view.target), /chats.voice.loadfail/);
  const retry = byTag(view.target, 'button').find((b) => /chats.voice.retry/.test(text(b)));
  assert.ok(retry, 'a button to try again');
  await click(retry);
  assert.equal(clips.length, 2);
  assert.equal(players.length, 1);
  assert.doesNotMatch(text(view.target), /chats.voice.loadfail/);
  const words = readFileSync(new URL('../src/lib/i18n/ns/chats.js', import.meta.url), 'utf8');
  for (const k of ['loadfail', 'retry']) assert.equal((words.match(new RegExp(`'chats\.voice\.${k}':`, 'g')) || []).length, 2, k);
});

// the item of a voice message copies its text, not the name of its clip: the label says the same
test('the menu of a voice message offers to copy its text', () => {
  const menu = readFileSync(new URL('../src/lib/features/chat/MessageMenu.svelte', import.meta.url), 'utf8');
  assert.ok(menu.includes("{m.file && !parseVoice(m) ? $t('chats.copyName') : $t('chats.copyText')}"), 'the label');
  assert.ok(menu.includes('copy(m.file && !parseVoice(m) ? m.file.name : m.text)'), 'what is copied');
});

test('the window is wired: the button where the field is empty, the bubble, no second file card', () => {
  const src = (f) => readFileSync(new URL('../src/lib/' + f, import.meta.url), 'utf8');
  assert.match(src('features/chat/Composer.svelte'), /!editing && !text\.trim\(\)[^]*?<VoiceButton/);
  assert.match(src('features/chat/MessageBubble.svelte'), /<VoiceNote/);
  assert.match(src('features/chat/ThreadPanel.svelte'), /<VoiceNote/);
  assert.match(src('features/chat/ChatInfo.svelte'), /!x\.voiceNote/);
  assert.match(chatsSource(), /export async function sendVoice[^]*?App\.ChatSendVoice/);
  assert.match(chatsSource(), /export async function voiceClip[^]*?App\.ChatVoiceClip/);
  for (const k of ['record', 'denied', 'short', 'release', 'play']) assert.equal((src('i18n/ns/chats.js').match(new RegExp(`'chats\\.voice\\.${k}':`, 'g')) || []).length, 2, k);
});
