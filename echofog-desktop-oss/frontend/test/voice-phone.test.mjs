import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { startRecording, micError } from '../src/lib/voice.js';
import { NAMES_NOT_ON_PHONE } from '../src/lib/platform.js';

// 985: on the phone a voice message asks the host first (a press, an indicator), tells it when it is over, and ends
// at the host's word when the app leaves the front. The host's microphone is not the call's.

function world({ arm = { ok: true } } = {}) {
  const log = [];
  let stopHandler = null;
  const stream = { getTracks: () => [{ stop: () => log.push('track-stop') }] };
  const env = {
    navigator: { mediaDevices: { getUserMedia: async () => { log.push('getUserMedia'); return stream; } } },
    MediaRecorder: class {
      static isTypeSupported() { return true; }
      constructor() { this.state = 'inactive'; }
      start() { this.state = 'recording'; log.push('rec-start'); }
      stop() { this.state = 'inactive'; queueMicrotask(() => { this.ondataavailable?.({ data: new Blob([new Uint8Array([1])]) }); this.onstop?.(); }); }
    },
    AudioContext: class {
      createMediaStreamSource() { return { connect() {} }; }
      createAnalyser() { return { getByteTimeDomainData: (a) => a.fill(128) }; }
      createMediaStreamDestination() { return { stream: {} }; }
      resume() { return Promise.resolve(); }
      close() { return Promise.resolve(); }
    },
    __efandroid: {
      voice: {
        arm: async () => { log.push('arm'); return arm; },
        done: async () => { log.push('done'); return { ok: true }; },
        onStop: (cb) => { stopHandler = cb; return () => { stopHandler = null; log.push('unsubscribed'); }; },
      },
    },
  };
  return { env, log, stopNow: () => stopHandler?.() };
}

test('the host is asked before the microphone, and told when the recording is over', async () => {
  const w = world();
  const r = await startRecording({}, w.env);
  assert.deepEqual(w.log.slice(0, 3), ['arm', 'getUserMedia', 'rec-start']);
  await r.stop();
  assert.ok(w.log.includes('done'), w.log.join());
  assert.ok(w.log.indexOf('track-stop') < w.log.indexOf('done'), 'the microphone is released before the host is told');
});

test('a refusal of the host is a refusal of the microphone: the page never asks the web view for it', async () => {
  for (const [error, key] of [['gesture', 'chats.voice.denied'], ['denied', 'chats.voice.denied'], ['busy', 'chats.voice.failed']]) {
    const w = world({ arm: { error } });
    await assert.rejects(startRecording({}, w.env), (err) => micError(err) === key);
    assert.ok(!w.log.includes('getUserMedia'), error);
  }
});

test('the host\'s stop ends the recording without sending it', async () => {
  const w = world();
  let aborted = 0;
  const r = await startRecording({ onAbort: () => aborted++ }, w.env);
  w.stopNow();
  assert.equal(aborted, 1);
  assert.ok(w.log.includes('done'));
  assert.ok(w.log.includes('track-stop'));
  await assert.rejects(r.stop(), /over/);
});

test('a microphone that fails to start tells the host that nothing records', async () => {
  const w = world();
  w.env.navigator.mediaDevices.getUserMedia = async () => { w.log.push('getUserMedia'); throw Object.assign(new Error('x'), { name: 'NotAllowedError' }); };
  await assert.rejects(startRecording({}, w.env));
  assert.ok(w.log.includes('done'), w.log.join());
});

test('the names of a voice message are on the phone, not written down as lacking', () => {
  const lacking = new Set(Object.values(NAMES_NOT_ON_PHONE).flat());
  for (const n of ['ChatSendVoice', 'ChatVoiceClip', 'SetVoiceAutoDownload']) assert.ok(!lacking.has(n), n);
  const dir = new URL('../../../echofog-core-oss/mobile/', import.meta.url);
  const text = ['screens_chat.go', 'screens_spaces.go', 'screens_settings.go', 'screens.go']
    .map((f) => { try { return readFileSync(new URL(f, dir), 'utf8'); } catch (_) { return ''; } }).join('\n');
  for (const n of ['ChatSendVoice', 'ChatVoiceClip', 'SetVoiceAutoDownload']) assert.match(text, new RegExp(`"${n}":`), n);
});

test('the bridge gives the page the voice requests of the host', () => {
  const bridge = readFileSync(new URL('../src/lib/android/bridge.js', import.meta.url), 'utf8');
  assert.match(bridge, /voice: \{[\s\S]*arm: \(\) => ask\('voice\.arm'\)[\s\S]*done: \(\) => ask\('voice\.done'\)/);
  assert.match(bridge, /on\('voice:stop'/);
});
