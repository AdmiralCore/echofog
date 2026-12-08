import { callSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { remoteVideo, cameraQualityId, cameraConstraints, nextFacing, cameraProblem } from '../src/lib/phonecamera.js';

// PHONE-VIDEO-CALL-1: the camera in a call of two on the phone.
const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
const phone = async (on) => {
  globalThis.window = on ? { __efandroid: {} } : {};
  return import('../src/lib/platform.js?cam=' + on);
};

test('the picture of the other person is the first video line of the call, not a screen or a preview', () => {
  const a = { id: 'a' };
  const b = { id: 'b' };
  assert.equal(remoteVideo({ 'local:camera': a, s0: b, p0: b }), null);
  assert.equal(remoteVideo({ 'local:camera': a, v1: b }), b);
  assert.equal(remoteVideo({ v1: b, v0: a }), a, 'the lowest line');
  assert.equal(remoteVideo(null), null);
});

test('a phone sends 360p, 720p only by choice; a computer keeps its own choice', () => {
  assert.equal(cameraQualityId({ phone: true, hd: false, fallback: '720p30' }), '360p30');
  assert.equal(cameraQualityId({ phone: true, hd: true, fallback: '360p30' }), '720p30');
  assert.equal(cameraQualityId({ phone: false, hd: true, fallback: '1080p60' }), '1080p60');
});

test('the camera of a phone is asked by the side it faces, a computer\'s by the device', () => {
  const q = { width: 640, height: 360, fps: 30 };
  const p = cameraConstraints({ phone: true, facing: 'environment', quality: q, deviceId: 'd1' });
  assert.deepEqual(p.video.facingMode, { ideal: 'environment' });
  assert.equal(p.video.deviceId, undefined, 'no device pinned on the phone: the side is the choice');
  assert.equal(p.audio, false);
  const c = cameraConstraints({ phone: false, facing: 'user', quality: q, deviceId: 'd1' });
  assert.deepEqual(c.video.deviceId, { exact: 'd1' });
  assert.equal(c.video.facingMode, undefined);
  assert.equal(nextFacing('user'), 'environment');
  assert.equal(nextFacing('environment'), 'user');
  assert.equal(nextFacing(''), 'environment');
});

test('a refused camera is told plainly and offers the settings, except when the camera is just busy', () => {
  assert.equal(cameraProblem('NotAllowedError'), 'denied');
  assert.equal(cameraProblem('NotReadableError'), 'busy');
  assert.equal(cameraProblem('NotFoundError'), 'none');
  assert.equal(cameraProblem('anything'), 'failed');
});

test('the phone offers the camera of a call and not the screen or the streams', async () => {
  const { offers, NOT_ON_PHONE, NAMES_NOT_ON_PHONE } = await phone(true);
  assert.equal(offers('videoCall'), true);
  assert.equal(offers('screenShare'), false);
  assert.ok(NOT_ON_PHONE.includes('screenShare') && !NOT_ON_PHONE.includes('videoCall'));
  for (const n of ['StartStream', 'StopScreenShare', 'WatchStream', 'UnwatchStream', 'GetStreamQualities']) {
    assert.ok(!NAMES_NOT_ON_PHONE.screenShare.includes(n), n + ' is the phone\'s');
    assert.ok(!NAMES_NOT_ON_PHONE.videoCall, 'no group of that name is left');
  }
  for (const n of ['StartNativeScreen', 'ListScreenSources', 'SaveStreamLog']) assert.ok(NAMES_NOT_ON_PHONE.screenShare.includes(n), n);
  delete globalThis.window;
});

test('the phone screen of a call carries the camera: the other picture full, mine small, flip, quality, settings', () => {
  const s = read('components/call/PhoneCall.svelte');
  assert.match(s, /remoteVideo\(\$videoStreams\)/);
  assert.match(s, /\$videoStreams\['local:camera'\]/);
  assert.match(s, /toggleVideo/);
  assert.match(s, /callService\.flipCamera\(\)/);
  assert.match(s, /callService\.setCameraHd\(/);
  assert.match(s, /callService\.openCameraSettings\(\)/);
  assert.match(s, /cameraProblem|s\.cameraProblem/);
});

test('the service puts the camera out when the host says the window went behind, and reads a refusal', () => {
  const s = callSource();
  assert.match(s, /EventsOn\('call:camera_off'/);
  assert.match(s, /EventsOn\('call:camera_denied'/);
  assert.match(s, /cameraConstraints\(/);
  assert.match(s, /cameraQualityId\(/);
  const bridge = read('android/bridge.js');
  assert.match(bridge, /openSettings/);
});

test('the screen-share button is not drawn where the phone cannot do it', () => {
  assert.match(read('components/call/CallControls.svelte'), /offers\('screenShare'\)/);
});

test('the words of the camera exist in both languages', async () => {
  const mod = await import('../src/lib/i18n/ns/android.js');
  for (const lang of ['en', 'ru']) {
    for (const k of ['call.phone.camera', 'call.phone.flip', 'call.phone.hd', 'call.phone.camDenied', 'call.phone.camBusy', 'call.phone.camNone', 'call.phone.camSettings']) {
      assert.ok(mod.default[lang][k], lang + ' ' + k);
    }
  }
});

// PHONE-VIDEO-SEND-1
import { openCamera, putCameraTrack, videoSent } from '../src/lib/phonecamera.js';

test('a camera held for a moment after the background is opened again once, after the pause', async () => {
  let n = 0;
  const gum = async () => { n++; if (n === 1) throw Object.assign(new Error('x'), { name: 'NotReadableError' }); return 'stream'; };
  assert.equal(await openCamera(gum, {}, 5), 'stream');
  assert.equal(n, 2);
  let m = 0;
  const bad = async () => { m++; throw Object.assign(new Error('x'), { name: 'NotReadableError' }); };
  await assert.rejects(openCamera(bad, {}, 5), { name: 'NotReadableError' });
  assert.equal(m, 2, 'only one more try');
  let k = 0;
  const denied = async () => { k++; throw Object.assign(new Error('x'), { name: 'NotAllowedError' }); };
  await assert.rejects(openCamera(denied, {}, 5), { name: 'NotAllowedError' });
  assert.equal(k, 1, 'a refusal is not repeated');
});

test('a camera line negotiated without sending is reported, not trusted', async () => {
  const put = async (current) => putCameraTrack({ direction: current, currentDirection: current, sender: { replaceTrack: async () => {} } }, {});
  assert.equal((await put('sendonly')).sends, true);
  assert.equal((await put('sendrecv')).sends, true);
  assert.equal((await put('recvonly')).sends, false);
  assert.equal((await put('inactive')).sends, false);
});

test('what the camera sender sends is read from the video outbound-rtp of the connection', async () => {
  const rows = [
    { id: 'c1', type: 'codec', mimeType: 'video/H264' },
    { id: 'o1', type: 'outbound-rtp', kind: 'audio', packetsSent: 900 },
    { id: 'o2', type: 'outbound-rtp', kind: 'video', packetsSent: 12, bytesSent: 3000, codecId: 'c1', encoderImplementation: 'OpenH264' },
  ];
  const pc = { getStats: async () => ({ forEach: (f) => rows.forEach(f) }) };
  const s = await videoSent(pc, { track: null });
  assert.equal(s.packets, 12);
  assert.equal(s.codec, 'video/H264');
  assert.equal(s.encoder, 'OpenH264');
  const none = await videoSent({ getStats: async () => ({ forEach: (f) => rows.slice(0, 2).forEach(f) }) }, {});
  assert.equal(none.packets, 0);
});

// 1011c: the sender is looked at several times before anything is said
import { watchSending } from '../src/lib/phonecamera.js';

test('a slow start is not a failure; a picture that does not leave and no picture are told apart', async () => {
  const live = { readyState: 'live', muted: false };
  const looks = (packets) => { let n = 0; const read = async () => ({ packets: packets[n++] ?? 0 }); return { read, count: () => n }; };
  const slow = looks([0, 0, 7]);
  assert.equal((await watchSending({ read: slow.read, track: live, alive: () => true, every: 1 })).problem, '');
  assert.equal(slow.count(), 3, 'stops at the first packets');
  const never = looks([]);
  assert.equal((await watchSending({ read: never.read, track: live, alive: () => true, every: 1 })).problem, 'nosend');
  assert.equal(never.count(), 5, 'ten seconds of looks, two apart');
  for (const track of [{ readyState: 'live', muted: true }, { readyState: 'ended', muted: false }]) {
    assert.equal((await watchSending({ read: looks([]).read, track, alive: () => true, every: 1 })).problem, 'failed');
  }
  let on = 2;
  assert.equal((await watchSending({ read: looks([]).read, track: live, alive: () => on-- > 0, every: 1 })).problem, null);
  assert.match(read('components/call/PhoneCall.svelte'), /'nosend' \? 'NoSend'/);
  assert.equal(read('i18n/ns/android.js').match(/'call\.phone\.camNoSend'/g).length, 2);
});
