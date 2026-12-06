import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { SOUNDS, synth, encodeWav } from '../src/lib/soundDefs.js';
import { SOUND_MAP, CLICK_SOUNDS, RING_SOUNDS, soundOf, allowed } from '../src/lib/soundMap.js';

// E19-SOUND-MAP-1: every event of the app has its own sound, the switches silence them, and the WAV files of the phone are
// rendered by a deterministic synthesizer (reports/SOUND-MAP-1.md).

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
const EVENTS = [
  'ui.button', 'ui.switch.on', 'ui.switch.off', 'ui.tab', 'ui.dialog.open', 'ui.dialog.close',
  'chat.send', 'chat.receive.open', 'chat.receive', 'chat.mention', 'chat.reaction', 'file.received', 'file.sent',
  'voice.rec.start', 'voice.rec.stop', 'voice.rec.cancel',
  'call.incoming', 'call.outgoing', 'call.connected', 'call.ended', 'call.busy', 'call.reconnect',
  'call.peer.join', 'call.peer.leave', 'call.mic.off', 'call.mic.on', 'call.screen.start', 'call.screen.stop',
  'error', 'invite.accepted',
];

test('the map has every event of the app, each with a sound that exists', () => {
  const have = SOUND_MAP.map((r) => r.event);
  assert.deepEqual([...have].sort(), [...EVENTS].sort());
  for (const row of SOUND_MAP) {
    assert.ok(SOUNDS[row.sound], 'no sound ' + row.sound + ' for ' + row.event);
    assert.equal(soundOf(row.event), row.sound);
  }
});

test('the sounds differ: the clicks, the messages and the mention do not share one sound', () => {
  const pick = (e) => soundOf(e);
  const distinct = ['ui.button', 'ui.switch.on', 'ui.switch.off', 'ui.tab', 'ui.dialog.open', 'ui.dialog.close',
    'chat.receive.open', 'chat.receive', 'chat.mention', 'chat.reaction', 'file.received', 'file.sent',
    'voice.rec.start', 'voice.rec.stop', 'voice.rec.cancel', 'call.incoming', 'call.outgoing', 'call.busy', 'call.reconnect',
    'call.peer.join', 'call.peer.leave', 'call.screen.start', 'call.screen.stop', 'invite.accepted'];
  assert.equal(new Set(distinct.map(pick)).size, distinct.length);
});

test('each event of the map is played where the map says', () => {
  for (const row of SOUND_MAP) {
    assert.ok(row.where, 'no place for ' + row.event);
    assert.ok(src(row.where).includes("'" + row.event + "'"), row.event + ' is not played in ' + row.where);
  }
});

test('the switches: all, clicks, the ring', () => {
  const on = { enabled: true, volume: 0.6, clicks: true, ringtone: true };
  for (const s of Object.values(SOUND_MAP).map((r) => r.sound)) assert.equal(allowed(s, on), true, s);
  for (const s of Object.keys(SOUNDS)) assert.equal(allowed(s, { ...on, enabled: false }), false, s);
  for (const s of Object.keys(SOUNDS)) assert.equal(allowed(s, { ...on, volume: 0 }), false, s);
  assert.ok(CLICK_SOUNDS.length >= 5 && RING_SOUNDS.length >= 2);
  for (const s of CLICK_SOUNDS) assert.equal(allowed(s, { ...on, clicks: false }), false, s);
  for (const s of RING_SOUNDS) assert.equal(allowed(s, { ...on, ringtone: false }), false, s);
  assert.equal(allowed('receive', { ...on, clicks: false, ringtone: false }), true);
});

test('the synthesizer is deterministic, finite and soft', () => {
  for (const name of Object.keys(SOUNDS)) {
    const a = synth(name);
    const b = synth(name);
    assert.ok(a.length > 1000, name);
    assert.deepEqual(Buffer.from(encodeWav(a)), Buffer.from(encodeWav(b)), name);
    let peak = 0;
    for (const v of a) { assert.ok(Number.isFinite(v), name); peak = Math.max(peak, Math.abs(v)); }
    assert.ok(peak > 0.01 && peak < 0.9, name + ' peak ' + peak);
  }
});

test('a WAV file: RIFF, 16-bit mono at the rate, the length of the data', () => {
  const wav = encodeWav(synth('ring'), 44100);
  const b = Buffer.from(wav);
  assert.equal(b.toString('ascii', 0, 4), 'RIFF');
  assert.equal(b.toString('ascii', 8, 12), 'WAVE');
  assert.equal(b.readUInt16LE(20), 1);
  assert.equal(b.readUInt16LE(22), 1);
  assert.equal(b.readUInt32LE(24), 44100);
  assert.equal(b.readUInt16LE(34), 16);
  assert.equal(b.readUInt32LE(40), b.length - 44);
});
