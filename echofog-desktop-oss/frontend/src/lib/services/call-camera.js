// A part of the call service (call.service.js).
import { get } from 'svelte/store';
import { tr } from '../i18n/index.js';
import { log, errAttrs } from '../uilog.js';
import { onPhone } from '../platform.js';
import { cameraQualityId, openCamera, cameraConstraints, cameraProblem, putCameraTrack, watchSending, videoSent, nextFacing } from '../phonecamera.js';
import { streamErrorMessage } from '../call-errors.js';
import { callState, savePrefs, app, videoStreams, safeCall } from './call-state.js';
import { applySenderQuality } from './call-sdp.js';

// The CallCamera part of CallService: its methods are copied onto the service (call.service.js).
export class CallCamera {
  async setCameraDevice(deviceId) {
    callState.update((s) => ({ ...s, camDeviceId: deviceId }));
    savePrefs({ cam: deviceId });
    if (get(callState).isCameraOn) {
      await this.stopCamera();
      await this.startCamera();
    }
  }

  async toggleCamera() {
    if (get(callState).isCameraOn) return this.stopCamera();
    return this.startCamera();
  }

  async startCamera() {
    if (!this.pc) return;
    const s = get(callState);
    const q = this.quality(cameraQualityId({
      phone: onPhone(), hd: s.cameraHd, fallback: s.qualities.find((x) => x.id === '720p30') ? '720p30' : s.selectedQualityId,
    }));
    this.cameraQ = q;
    callState.update((c) => ({ ...c, cameraProblem: '', streamError: '' }));
    // an old picture still held (a flip, a quick off and on) would make the new open fail as "busy"
    if (this.camera) this.camera.getTracks().forEach((t) => { t.onended = null; t.stop(); });
    this.camera = null;
    const streamId = 'camera_' + Date.now();
    try {
      await app().StartStream(streamId, 'camera', q.id);
    } catch (err) {
      log.warn('camera', 'the core refused the camera stream', errAttrs(err, { streamId, quality: q.id }));
      callState.update((c) => ({ ...c, streamError: streamErrorMessage(err, tr) }));
      return;
    }
    try {
      this.camera = await openCamera((c) => navigator.mediaDevices.getUserMedia(c), cameraConstraints({
        phone: onPhone(), facing: s.cameraFacing, quality: q, deviceId: s.camDeviceId,
      }));
    } catch (err) {
      log.warn('camera', 'camera did not open', errAttrs(err, { streamId, device: s.camDeviceId ? 'chosen' : 'default' }));
      await app().StopScreenShare?.(streamId);
      callState.update((c) => ({ ...c, streamError: tr('call.err.camera'), cameraProblem: cameraProblem(err?.name) }));
      return;
    }
    const track = this.camera.getVideoTracks()[0];
    track.onended = () => {
      log.info('camera', 'camera stopped (unplugged or taken by another app)', { streamId });
      this.stopCamera();
    };
    try {
      const put = await putCameraTrack(this.tx.camera, track);
      if (!put.sends) log.warn('camera', 'the camera line was negotiated without sending', { direction: put.direction, current: put.current });
    } catch (err) {
      log.error('camera', 'could not put the camera into the call', errAttrs(err, { streamId }));
      await this.stopCamera();
      return;
    }
    await applySenderQuality(this.tx.camera.sender, q);
    const cs = track.getSettings?.() || {};
    log.info('camera', 'camera on', { streamId, width: cs.width, height: cs.height, fps: cs.frameRate });
    this.watchCameraSend(streamId, track);
    videoStreams.update((v) => ({ ...v, 'local:camera': this.camera }));
    callState.update((c) => ({ ...c, isCameraOn: true, cameraStreamId: streamId }));
    this.refreshDevices();
  }

  // After the camera went on, say what really leaves: a camera that sends nothing (no frames from the device, no
  // H264 encoder in the webview, a line that is not sending) must be in the log, not only "camera on".
  async watchCameraSend(streamId, track) {
    const pc = this.pc;
    const tx = this.tx?.camera;
    try {
      const { problem, sent } = await watchSending({
        read: () => videoSent(pc, tx.sender),
        track,
        alive: () => this.pc === pc && this.camera?.getVideoTracks()[0] === track,
      });
      if (problem === null) return;
      const info = { streamId, packets: sent.packets, codec: sent.codec, encoder: sent.encoder, limit: sent.limit,
        direction: tx.direction, current: tx.currentDirection, muted: track.muted, state: track.readyState };
      if (!problem) log.info('camera', 'camera is sending', info);
      else {
        log.error('camera', 'camera is on but nothing is sent', info);
        callState.update((c) => ({ ...c, cameraProblem: problem }));
      }
    } catch (e) {
      log.warn('camera', 'could not read what the camera sends', errAttrs(e, { streamId }));
    }
  }

  /** A phone: the other side of the camera (front, rear), at once when it is on. */
  async flipCamera() {
    callState.update((c) => ({ ...c, cameraFacing: nextFacing(c.cameraFacing) }));
    if (get(callState).isCameraOn) {
      await this.stopCamera();
      await this.startCamera();
    }
  }

  /** A phone: 720p instead of 360p, at once when the camera is on. */
  async setCameraHd(on) {
    callState.update((c) => ({ ...c, cameraHd: !!on }));
    if (get(callState).isCameraOn) {
      await this.stopCamera();
      await this.startCamera();
    }
  }

  /** The page of the app in the system's settings, where a refused camera is allowed (the host opens it). */
  openCameraSettings() {
    return window.__efandroid?.openSettings?.();
  }

  async stopCamera() {
    const id = get(callState).cameraStreamId;
    this.camera?.getTracks().forEach((t) => { t.onended = null; t.stop(); });
    this.camera = null;
    try { await this.tx?.camera.sender.replaceTrack(null); } catch (_) { /* closed */ }
    if (id) {
      log.info('camera', 'camera off', { streamId: id });
      await safeCall('StopScreenShare', id);
    }
    videoStreams.update((v) => { const n = { ...v }; delete n['local:camera']; return n; });
    callState.update((c) => ({ ...c, isCameraOn: false, cameraStreamId: null, cameraProblem: c.isCameraOn ? '' : c.cameraProblem }));
  }
}
