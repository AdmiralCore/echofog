import { test } from 'node:test';
import assert from 'node:assert/strict';
import { moduleOf } from './hide-stubs.mjs';
import { callTag } from '../src/lib/calltag.js';

// CALLID-LOG-1: the ID of a call is its secret. No line of the app's log holds it, only the start of its hash.

globalThis.localStorage = { length: 0, key: () => null, getItem: () => null, setItem: () => {}, removeItem: () => {} };
globalThis.setInterval = () => 0;
globalThis.window = {};
console.debug = console.warn = console.error = () => {};

const ID = 'room_0123456789abcdef01234567';
const TAG = 'c0re7a65'; // what the core makes of the ID

const lines = [];
let refuse = false;
const core = {
  CallTag: async (id) => (id === ID ? TAG : ''),
  LogUI: (level, component, msg, attrs) => { lines.push(msg + ' ' + JSON.stringify(attrs)); },
  JoinRoom: async () => { if (refuse) throw new Error('нет'); return ''; },
  SubmitCallAnswer: async () => {}, LeaveRoom: async () => {}, SetVADState: () => {},
};
window.go = { main: { App: core } };
globalThis.RTCPeerConnection = class {
  constructor() { this.iceGatheringState = 'complete'; this.lines = Array.from({ length: 28 }, () => ({ sender: { replaceTrack: async () => {} }, setCodecPreferences() {} })); }
  async setRemoteDescription() {}
  async createAnswer() { return { type: 'answer', sdp: '' }; }
  async setLocalDescription(d) { this.localDescription = d; }
  getTransceivers() { return this.lines; }
  addEventListener() {}
  removeEventListener() {}
  async getStats() { return new Map(); }
  close() {}
};
const stubs = {
  '../api.js': { App: new Proxy(core, { get: (t, k) => t[k] ?? (k === 'then' ? undefined : async () => null) }), on: () => () => {}, errText: String },
  '../uilog.js': await import('../src/lib/uilog.js'),
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});
const { callService } = await import('../src/lib/services/call.service.js?stubbed');
for (const f of ['ensureEvents', 'ensureAudioContext', 'watchConnection', 'preferH264', 'startLevelMonitor', 'startStatsLog', 'refreshDevices', 'loadQualities', 'checkNativeScreen', 'syncFromCore']) callService[f] = () => {};
callService.logStats = async () => {};
callService.openMic = async () => {
  const track = { enabled: true, stop() {}, clone() { return { enabled: true, stop() {} }; } };
  return { getAudioTracks: () => [track], getTracks: () => [track] };
};

const clean = (said) => {
  const line = lines.find((l) => l.startsWith(said));
  assert.ok(line, 'the log has the line: ' + said);
  assert.ok(line.includes(TAG), 'with the fingerprint the core made: ' + line);
  for (const l of lines) assert.ok(!l.includes(ID.slice(5, 17)), 'no part of the ID: ' + l);
};

test('joining and leaving a call writes no ID of it', async () => {
  lines.length = 0;
  await callService.joinCall(ID, 'k');
  await callService.leaveCall();
  for (const said of ['joining the call', 'joined the call', 'leaving the call']) clean(said);
});

test('a join that fails writes no ID of the call either', async () => {
  lines.length = 0;
  refuse = true;
  await assert.rejects(callService.joinCall(ID, 'k'));
  refuse = false;
  clean('joining the call failed');
});

test('the window makes no fingerprint of its own: without the core a line holds none, never the ID', async () => {
  assert.equal(await callTag(core, ID), TAG);
  assert.equal(await callTag({}, ID), '');
  assert.equal(await callTag({ CallTag: async () => { throw new Error('no'); } }, ID), '');
  assert.equal(await callTag(undefined, ID), '');
});
