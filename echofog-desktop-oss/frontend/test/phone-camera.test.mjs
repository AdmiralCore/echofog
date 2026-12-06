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
  const s = read('services/call.service.js');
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
