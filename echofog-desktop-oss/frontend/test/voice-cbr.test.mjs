import { test } from 'node:test';
import assert from 'node:assert/strict';
import { moduleOf } from './hide-stubs.mjs';

// CALL-VOICE-CBR: the size of a voice packet must not follow speech, so the window asks its Opus encoder for a
// constant bitrate and no DTX on the microphone line of every offer of the bridge, unless the person chose to save
// traffic.

globalThis.localStorage = { length: 0, key: () => null, getItem: () => null, setItem: () => {}, removeItem: () => {} };
globalThis.setInterval = () => 0;
globalThis.window = {};

// the layout of the bridge's offer as far as it matters here: the microphone, a camera, a screen, the screen's sound
const audio = (mid, fmtp) => `m=audio 9 UDP/TLS/RTP/SAVPF 111 118 0\r\na=mid:${mid}\r\na=rtpmap:111 opus/48000/2\r\n`
  + (fmtp ? `a=fmtp:111 ${fmtp}\r\n` : '')
  + 'a=rtpmap:118 opus/48000\r\na=rtpmap:0 PCMU/8000';
const video = (mid) => `m=video 9 UDP/TLS/RTP/SAVPF 102\r\na=mid:${mid}\r\na=rtpmap:102 H264/90000`;
// the whisper's own voice line comes after the 4 local lines and the received ones (WHISPER_TX in call.service.js)
const WHISPER_LINE = 29;
const between = Array.from({ length: WHISPER_LINE - 4 }, (_, i) => video(4 + i));
const offerWith = (micFmtp) => ['v=0\r\ns=-', audio(0, micFmtp), video(1), video(2), audio(3, 'minptime=10;useinbandfec=1'), ...between, audio(WHISPER_LINE, micFmtp)].join('\r\n') + '\r\n';
const offer = offerWith('minptime=10;useinbandfec=1;cbr=0');

const given = [];
const answered = [];
const core = { JoinRoom: async () => offer, RestartCallBridge: async () => offer, SubmitCallAnswer: async (sdp) => { answered.push(sdp); }, LeaveRoom: async () => {}, SetVADState: () => {} };
window.go = { main: { App: core } };
globalThis.RTCPeerConnection = class {
  constructor() { this.iceGatheringState = 'complete'; this.lines = Array.from({ length: 28 }, () => ({ sender: { replaceTrack: async () => {} }, setCodecPreferences() {} })); }
  async setRemoteDescription(d) { given.push(d.sdp); }
  async createAnswer() { return { type: 'answer', sdp: offerWith('minptime=10;useinbandfec=1') }; }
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
// the real one beside the stand-ins: it is what is tested
const cbr = await import('../src/lib/voicecbr.js');
stubs['../voicecbr.js'] = { opusVoice: cbr.opusVoice, voiceSaveTraffic: cbr.voiceSaveTraffic };
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});
const { callService } = await import('../src/lib/services/call.service.js?stubbed');
const { opusVoice, voiceSaveTraffic } = cbr;
for (const f of ['ensureEvents', 'ensureAudioContext', 'watchConnection', 'preferH264', 'startLevelMonitor', 'startStatsLog', 'refreshDevices', 'loadQualities', 'checkNativeScreen', 'syncFromCore']) callService[f] = () => {};
callService.logStats = async () => {};
callService.openMic = async () => {
  const track = { enabled: true, stop() {}, clone() { return { enabled: true, stop() {} }; } };
  return { getAudioTracks: () => [track], getTracks: () => [track] };
};

const sections = (sdp) => sdp.split(/\r\n(?=m=)/).slice(1);
const fmtp = (section, pt) => Object.fromEntries((new RegExp(`a=fmtp:${pt} ([^\\r\\n]*)`).exec(section)?.[1] ?? '').split(';').filter(Boolean).map((p) => p.split('=')));
const constant = { cbr: '1', usedtx: '0', maxaveragebitrate: '24000' };

// both voice lines: the microphone and the whisper's branch of it
function micIsConstant(sdp, where) {
  lineIsConstant(sdp, 0, where);
  lineIsConstant(sdp, WHISPER_LINE, `${where}, whisper line`);
}

function lineIsConstant(sdp, line, where) {
  const mic = sections(sdp)[line];
  for (const pt of [111, 118]) {
    const got = fmtp(mic, pt);
    for (const [k, v] of Object.entries(constant)) assert.equal(got[k], v, `${where}: ${k} of payload type ${pt}`);
  }
  assert.equal(fmtp(mic, 111).useinbandfec, '1', `${where}: the other parameters stay`);
  assert.equal((mic.match(/cbr=/g) || []).length, 2, `${where}: one cbr per payload type`);
  assert.equal(fmtp(mic, 0).cbr, undefined, `${where}: only Opus`);
}

test('the microphone line asks for a constant bitrate and no DTX, other lines are left alone', () => {
  const out = opusVoice(offer, [0], false);
  lineIsConstant(out, 0, 'opusVoice');
  assert.deepEqual(sections(out).slice(1), sections(offer).slice(1));
  assert.equal(out.endsWith('\r\n'), true);
  // a line with no parameters yet gets them
  assert.equal(fmtp(sections(opusVoice(offerWith(''), [0], false))[0], 111).cbr, '1');
});

test('saving traffic leaves the offer as it came', () => {
  assert.equal(opusVoice(offer, [0], true), offer);
});

test('a call is joined and its link restarted with a constant bitrate by default', async () => {
  given.length = 0;
  assert.equal(await callService.joinCall('c1', 'k'), true);
  micIsConstant(given.at(-1), 'join');
  await callService.restartLink(callService.pc);
  micIsConstant(given.at(-1), 'restart');
  await callService.leaveCall();
});

// the core reads from the answer whether the voice is constant: it then pads a whisper's silence and sends the
// speaking indicator on a timer
test('the answer says the same of the microphone', async () => {
  answered.length = 0;
  assert.equal(await callService.joinCall('c3', 'k'), true);
  micIsConstant(answered.at(-1), 'answer of the join');
  await callService.restartLink(callService.pc);
  micIsConstant(answered.at(-1), 'answer of the restart');
  await callService.leaveCall();
  voiceSaveTraffic.set(true);
  assert.equal(await callService.joinCall('c4', 'k'), true);
  assert.equal(fmtp(sections(answered.at(-1))[0], 111).cbr, undefined);
  await callService.leaveCall();
  voiceSaveTraffic.set(false);
});

test('with saving traffic on, the call keeps the offer of the microphone', async () => {
  voiceSaveTraffic.set(true);
  given.length = 0;
  assert.equal(await callService.joinCall('c2', 'k'), true);
  assert.equal(sections(given.at(-1))[0], sections(offer)[0]);
  assert.equal(sections(given.at(-1))[WHISPER_LINE], sections(offer)[WHISPER_LINE]);
  await callService.leaveCall();
  voiceSaveTraffic.set(false);
});
