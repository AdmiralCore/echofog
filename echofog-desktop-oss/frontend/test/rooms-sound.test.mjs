import { test } from 'node:test';
import assert from 'node:assert/strict';
import { moduleOf } from './hide-stubs.mjs';

// K9b: a microphone and a sound that are off stay off when the media move into another room. The call service, the
// call store and the rooms are the real ones; the devices, the connection and the core are stand-ins.

globalThis.localStorage = { length: 0, key: () => null, getItem: () => null, setItem: () => {}, removeItem: () => {} };
globalThis.setInterval = () => 0;
globalThis.window = {};

const joins = []; // how the microphone was when the core was asked to join
let track;
const core = {
  JoinRoom: async (callId) => { joins.push({ callId, enabled: track.enabled }); return ''; },
  SubmitCallAnswer: async () => {}, LeaveRoom: async () => {}, SetVADState: () => {},
  SetWhisperReceiveState: (_s, _g, deaf) => { core.deaf = deaf; },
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
  '../door.js': { isDoorCall: () => false },
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});
const service = await import('../src/lib/services/call.service.js?stubbed');
const { callService, callState } = service;
for (const f of ['ensureEvents', 'ensureAudioContext', 'watchConnection', 'preferH264', 'startLevelMonitor', 'startStatsLog', 'refreshDevices', 'loadQualities', 'checkNativeScreen', 'syncFromCore']) callService[f] = () => {};
callService.logStats = async () => {};
callService.openMic = async () => {
  track = { enabled: true, stop() {}, clone() { return { enabled: this.enabled, stop() {} }; } };
  return { getAudioTracks: () => [track], getTracks: () => [track] };
};
stubs['../services/call.service.js'] = { callState, callService };
const store = await import('../src/lib/stores/call.store.js?stubbed');
stubs['./call.store.js'] = { peerInfo: store.peerInfo, startCall: store.startCall, endCall: store.endCall, forgetRoom: store.forgetRoom };
const rooms = await import('../src/lib/stores/rooms.js?stubbed');
const { get } = await import('./svelte-store-stub.mjs');

const other = { kind: 'callother', groupId: 'g', room: 'r', callId: 'c2', coordinator: 'k', count: 3 };
const move = { followMove: () => rooms.followMove({ ...other, kind: 'callmove' }), goToOther: () => { rooms.otherRoomSeen(other); return rooms.goToOther(); } };

async function inTheRoom() {
  await callService.leaveCall();
  assert.equal(await store.startCall({ alias: 'a', callId: 'c1', coordinator: 'k', chatId: 'g:g', room: 'r' }), true, get(callState).error);
}

for (const [way, go] of Object.entries(move)) {
  test(way + ': a microphone and a sound that are off stay off in the other room', async () => {
    await inTheRoom();
    callService.toggleDeafen();
    assert.deepEqual([get(callState).isMicMuted, get(callState).isDeafened], [true, true]);
    joins.length = 0;
    core.deaf = undefined;
    await go();
    assert.deepEqual(joins, [{ callId: 'c2', enabled: false }], 'the microphone is off before the core joins');
    assert.deepEqual([get(callState).inCall, get(callState).isMicMuted, get(callState).isDeafened, track.enabled], [true, true, true, false]);
    assert.equal(core.deaf, true, 'the core knows we do not hear');
    callService.toggleDeafen(); // hearing again gives the microphone back as it was before
    assert.deepEqual([get(callState).isMicMuted, track.enabled], [false, true]);
  });

  test(way + ': a microphone alone that is off stays off, one that is on stays on', async () => {
    await inTheRoom();
    callService.toggleMic();
    joins.length = 0;
    await go();
    assert.deepEqual([joins[0].enabled, get(callState).isMicMuted, get(callState).isDeafened], [false, true, false]);
    await inTheRoom();
    joins.length = 0;
    await go();
    assert.deepEqual([joins[0].enabled, get(callState).isMicMuted], [true, false]);
  });
}

test('an ordinary join after that starts with the microphone on', async () => {
  await inTheRoom();
  callService.toggleDeafen();
  await inTheRoom();
  assert.deepEqual([get(callState).isMicMuted, get(callState).isDeafened, track.enabled], [false, false, true]);
});

test('two halves of a group call become one: what was off stays off', async () => {
  await callService.leaveCall();
  assert.equal(await store.startCall({ alias: 'a', callId: 'c1', coordinator: 'k', chatId: 'g:g' }), true, get(callState).error);
  callService.toggleDeafen();
  joins.length = 0;
  core.deaf = undefined;
  await store.convergeGroupCall('g:g', 'c0', 'k');
  assert.deepEqual(joins, [{ callId: 'c0', enabled: false }]);
  assert.deepEqual([get(callState).isMicMuted, get(callState).isDeafened, core.deaf], [true, true, true]);
});
