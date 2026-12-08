import { get } from 'svelte/store';
import { createPace } from '../pace-loop.js';
import { tr } from '../i18n/index.js';
import { log, errAttrs } from '../uilog.js';
import { callTag } from '../calltag.js';
import { onPhone } from '../platform.js';
import { cameraQualityId, openCamera, cameraConstraints, cameraProblem, putCameraTrack, watchSending, videoSent, nextFacing } from '../phonecamera.js';
import { callErrorMessage, streamErrorMessage } from '../call-errors.js';
import { nativeLimit } from './streamrates.js';
import { observeVideo, probeScreenHz, screenHz } from '../framepace.js';
import { createLinkKeeper } from '../medialink.js';
import { createDeferredRetry, createRebuildGate, createNoFrameEscalation, createShowWatch, shownFrames, readInbound } from '../bridgewatch.js';
import { app, callState, freshState, short, speakLevels, videoStreams, savePrefs, safeCall } from './call-state.js';
import { bridgeOffer, LOCAL_LINES, AUDIO_SLOTS, VIDEO_SLOTS, LOCAL, WHISPER_TX, STREAM_AUDIO_SLOTS, bridgeAnswer, waitIceGathering, applySenderQuality } from './call-sdp.js';
import { CallStats } from './call-stats.js';
import { CallWhisper } from './call-whisper.js';
import { CallBridge } from './call-bridge.js';
import { CallEvents } from './call-events.js';
import { CallAudio } from './call-audio.js';
import { CallMic } from './call-mic.js';
import { CallScreen } from './call-screen.js';
export { speakLevels, callState, videoStreams } from './call-state.js';
export { opusStereo } from './call-sdp.js';

class CallService {
  constructor() {
    this.pc = null;
    this.callGen = 0; // the number of the call: a rebuild that began in an earlier call checks it (FREEZE-3c G4)
    this.rebuild = null; // this call's rebuild pacer (one at a time, with a pause): made when the call joins (FREEZE-1e)
    this.cameraQ = null; // the camera's quality, set again on a rebuilt bridge (G5)
    this.tx = null;
    this.link = null; // restarts the loopback of the running call when it breaks (lib/medialink.js)
    this.mic = null;
    this.screen = null;
    this.camera = null;
    this.audioCtx = null;
    this.audioSlots = new Map(); // slot -> { gain, analyser, el, data }
    this.pace = createPace({ ctx: () => this.audioCtx, log, catchUp: (slot) => app().CallCatchUpView?.(slot) }); // the picture buffer of watched streams (lib/pace.js)
    this.selfAnalyser = null;
    this.levelTimer = null;
    this.eventsReady = false;
    this.lastSelfSpeaking = false;
    this.noticeTimer = null;
    this.muteOutput = false; // analyse but do not play remote audio (silent previews)
    // whisper: the branch of the microphone that goes out on its own line, and the track an incoming one plays on
    this.whisperTx = null;
    this.whisperTrack = null;
    this.whisperPlay = null;
    this.whispering = false;
    this.whisperTimer = null;
    this.whisperPoll = null;
    this.sharingSound = false; // a screen is shared with system sound ...
    this.screenSoundGuard = 'none'; // ... and how it keeps the app's own audio out
    // a headset plugged in or removed: the lists follow
    try { navigator.mediaDevices?.addEventListener('devicechange', () => this.refreshDevices()); } catch (_) { /* no media devices */ }
  }

  // --- lifecycle -------------------------------------------------------------------------

  /** `sound` is what was off in the call we come from ({ muted, deaf }): it stays off in this one. */
  async joinCall(callId, coordPeerId = '', sound = null) {
    if (this.pc) return true;
    const muted = !!sound?.muted, deaf = !!sound?.deaf;
    callState.update((s) => ({ ...freshState(s), connecting: true, callId, isMicMuted: muted, isDeafened: deaf }));
    this.ensureEvents();
    const tag = await callTag(app(), callId);
    log.info('call', 'joining the call', { call: tag, coordinator: short(coordPeerId) });
    try {
      this.ensureAudioContext();
      this.mic = await this.openMic().catch((e) => {
        log.warn('call', 'microphone did not open, joining without it', errAttrs(e, { device: get(callState).micDeviceId ? 'chosen' : 'default' }));
        return null;
      });
      // off before the track is on the connection: not a sample of it reaches the room
      if (muted) this.mic?.getAudioTracks().forEach((t) => { t.enabled = false; });
      callState.update((s) => ({ ...s, hasMic: !!this.mic, isMicMuted: !this.mic || muted }));

      const pc = new RTCPeerConnection({ iceServers: [] });
      this.pc = pc;
      pc.ontrack = (ev) => this.onTrack(ev);
      this.watchConnection(pc);

      if (!app().JoinRoom) throw new Error(tr('call.err.unavailable'));
      const offer = await app().JoinRoom(callId, coordPeerId);
      // ask the browser to send the screen's sound in stereo (the bridge forwards it untouched)
      await pc.setRemoteDescription({ type: 'offer', sdp: bridgeOffer(offer) });

      const t = pc.getTransceivers();
      if (t.length < LOCAL_LINES + AUDIO_SLOTS + VIDEO_SLOTS) throw new Error(tr('call.err.bridge'));
      this.tx = { mic: t[LOCAL.mic], camera: t[LOCAL.camera], screen: t[LOCAL.screen], screenAudio: t[LOCAL.screenAudio] };
      for (const role of ['mic', 'camera', 'screen', 'screenAudio']) this.tx[role].direction = 'sendonly';
      this.whisperTx = t.length > WHISPER_TX ? t[WHISPER_TX] : null;
      if (this.whisperTx) this.whisperTx.direction = 'sendonly';
      this.preferH264(this.tx.camera);
      this.preferH264(this.tx.screen);
      if (this.mic) await this.tx.mic.sender.replaceTrack(this.mic.getAudioTracks()[0]);
      await this.openWhisperBranch();
      try { app().SetWhisperLine?.(!!this.whisperTrack); } catch (_) { /* no core */ } // wv is announced only with the line

      // and to decode the sound of watched streams in stereo
      const answer = await pc.createAnswer();
      const first = LOCAL_LINES + AUDIO_SLOTS + VIDEO_SLOTS;
      const streamLines = Array.from({ length: STREAM_AUDIO_SLOTS }, (_, i) => first + i);
      await pc.setLocalDescription({ type: 'answer', sdp: bridgeAnswer(answer.sdp, streamLines) });
      await waitIceGathering(pc, 1500);
      await app().SubmitCallAnswer(pc.localDescription.sdp);
      // this call's rebuild pacer: one rebuild at a time, a pause between, a refused one deferred (FREEZE-1e)
      this.rebuild = createDeferredRetry({ gate: createRebuildGate(), run: (pc) => this.rebuildNow(pc) });
      // three failed restarts: the core rebuilds the bridge and the window moves onto it (rebuildBridge)
      this.link = createLinkKeeper({ restart: () => this.restartLink(pc), alive: () => this.pc === pc, log, onFailed: () => this.rebuildBridge(pc) });
      // a picture that stops moving on the window, or a bridge that failed, is a dead bridge (bridgewatch.js, FREEZE-1b F1)
      // restarts that come up with no frame after them escalate to a rebuilt bridge (FREEZE-1c item 2)
      this.noFrame = createNoFrameEscalation({ onEscalate: () => { if (this.pc === pc) { log.warn('call', 'the link is up but no picture comes: rebuilding the media bridge'); this.rebuildBridge(pc); } } });
      this.stall = createShowWatch({ readShown: async () => shownFrames(), readState: () => pc.connectionState, readStats: () => readInbound(pc), onProgress: () => { this.noFrame?.progressed(); this.rebuild?.cancel(); }, onStuck: () => { if (this.pc === pc) { log.warn("call", "the decoder is stuck: asking for a keyframe"); this.requestKeyframe(); } }, paused: () => typeof document !== "undefined" && document.hidden === true, onStall: () => { if (this.pc === pc) { log.warn('call', 'the bridge shows no new picture: restarting the link'); if (!this.noFrame?.stalled()) this.link?.lost(); } } });
      clearInterval(this.stallTimer);
      this.stallTimer = setInterval(() => this.stall?.tick(), 1000);

      this.startLevelMonitor();
      this.startStatsLog();
      log.info('call', 'joined the call', { call: tag, mic: !!this.mic, transceivers: t.length, ice: pc.iceGatheringState });
      callState.update((s) => ({ ...s, inCall: true, connecting: false }));
      app().SetMicMuted?.(get(callState).isMicMuted);
      if (muted) app().SetVADState?.(false, 0);
      if (deaf) this.reportWhisperState();
      this.refreshDevices();
      this.loadQualities();
      this.checkNativeScreen();
      this.syncFromCore();
      return true;
    } catch (err) {
      log.error('call', 'joining the call failed', errAttrs(err, { call: tag }));
      const message = callErrorMessage(err, tr);
      await this.leaveCall();
      callState.update((s) => ({ ...s, error: message }));
      throw err;
    }
  }

  async leaveCall() {
    this.callGen = (this.callGen || 0) + 1; // a rebuild that is still under way belongs to the call that ended
    this.rebuild?.cancel(); // a deferred rebuild of the call that ended is dropped (FREEZE-1e)
    this.rebuild = null;
    this.link?.up();
    this.link = null;
    clearInterval(this.stallTimer);
    this.stallTimer = null;
    this.stall = null;
    clearInterval(this.levelTimer);
    this.levelTimer = null;
    speakLevels.set({});
    clearInterval(this.statsTimer);
    this.statsTimer = null;
    this.stopScreenPcm();
    if (this.pc) {
      await this.logStats('at leaving').catch(() => {});
      log.info('call', 'leaving the call', { call: await callTag(app(), get(callState).callId) });
    }
    await this.stopWhisper();
    this.closeWhisper();
    for (const s of [this.mic, this.screen, this.camera]) s?.getTracks().forEach((t) => { t.onended = null; t.stop(); });
    this.mic = this.screen = this.camera = null;
    for (const a of this.audioSlots.values()) {
      try { a.el.srcObject = null; a.source.disconnect(); } catch (_) { /* already gone */ }
    }
    this.audioSlots.clear();
    this.selfAnalyser = null;
    if (this.pc) {
      this.pace.stop();
      try { this.pc.close(); } catch (_) { /* closed */ }
      this.pc = null;
    }
    this.tx = null;
    const wasIn = get(callState).inCall || get(callState).connecting;
    if (wasIn && app().LeaveRoom) {
      try { await app().LeaveRoom(); } catch (e) { log.warn('call', 'leaving the room in the core failed', errAttrs(e)); }
    }
    videoStreams.set({});
    callState.update((s) => ({ ...freshState(s), error: s.error }));
  }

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

  // --- watching ----------------------------------------------------------------------------

  async watchStream(streamId, focus = false) {
    const s = get(callState);
    if (!s.watching.includes(streamId)) {
      if (s.watching.length >= VIDEO_SLOTS) {
        this.notify(tr('call.notice.maxStreams', { n: VIDEO_SLOTS }));
        return;
      }
      try {
        await app().WatchStream?.(streamId);
        log.info('call', 'watching a stream', { streamId });
      } catch (err) {
        log.warn('call', 'could not watch the stream', errAttrs(err, { streamId }));
        this.notify(streamErrorMessage(err, tr, 'call.err.watch'));
        return;
      }
    }
    callState.update((c) => ({
      ...c,
      watching: c.watching.includes(streamId) ? c.watching : [...c.watching, streamId],
      focusedStreamId: focus ? streamId : c.focusedStreamId,
    }));
  }

  async unwatchStream(streamId) {
    try { await app().UnwatchStream?.(streamId); } catch (e) { log.debug('call', 'unwatch failed (stream already gone)', errAttrs(e, { streamId })); }
    callState.update((c) => ({
      ...c,
      watching: c.watching.filter((id) => id !== streamId),
      focusedStreamId: c.focusedStreamId === streamId ? null : c.focusedStreamId,
    }));
  }

  focusStream(streamId) {
    callState.update((c) => ({ ...c, focusedStreamId: streamId }));
  }

  /** Remote video MediaStream of a stream, or the local preview of our own. */
  streamFor(streamId, $state, $videos) {
    if (streamId && streamId === $state.screenStreamId && $state.screenNative) {
      // the app's own capture: our screen as viewers get it, on the preview track
      const p = Object.keys($state.slots).find((k) => $state.slots[k].kind === 'preview' && $state.slots[k].streamId === streamId);
      return p ? $videos[p] || null : null;
    }
    if (streamId && streamId === $state.screenStreamId) return $videos['local:screen'] || null;
    if (streamId && streamId === $state.cameraStreamId) return $videos['local:camera'] || null;
    const slot = Object.keys($state.slots).find((k) => $state.slots[k].kind === 'video' && $state.slots[k].streamId === streamId);
    return slot ? $videos[slot] || null : null;
  }

  /** Raw totals of one stream for its stats overlay: the browser's side (capture, encoder or
   *  decoder) and the node's (packets sent, delivered, lost, dropped). The overlay diffs two of
   *  them for rates. own: our screen or camera; else the stream we watch, shown by media. */
  async tileStats(streamId, media, own) {
    const out = { at: performance.now(), own, browser: null, node: null };
    try {
      let report = null;
      const st = get(callState);
      if (own && streamId === st.screenStreamId && st.screenNative) {
        // the app's own capture: its totals in the shape of the browser's
        const n = await app().NativeScreenStats?.();
        if (n?.active) {
          out.browser = { captured: n.captured, repeats: n.repeats, superseded: n.superseded, keyframes: n.keyframes, keyBytes: n.keyBytes, qpAvg: n.qpAvg, qpMax: n.qpMax, steps: n.steps, gpu: n.gpu, encoded: n.encoded, frames: n.sent, dropped: n.skipped, bytes: n.bytes, packets: n.packets,
            width: n.width, height: n.height, codecTime: n.encodeSeconds, impl: n.encodeMode || n.encoder, hw: n.hardware, limit: nativeLimit(n.lowered) };
          // how long the last frame waited in the pacer (the desktop's capture, not the core's counters)
          out.pacerMs = typeof n.pacerDelayMs === 'number' ? n.pacerDelayMs : null;
        }
      } else if (own) {
        const tx = streamId === get(callState).cameraStreamId ? this.tx?.camera : this.tx?.screen;
        report = tx ? await tx.sender.getStats() : null;
      } else {
        const track = media?.getVideoTracks?.()[0];
        const rx = track && this.pc?.getReceivers().find((r) => r.track === track);
        report = rx ? await rx.getStats() : null;
      }
      const b = out.browser || {};
      // the sound's counters (the bridge's audio, STREAM-METRICS-1b): sent and received bytes, the
      // concealed samples, the jitter buffer, the samples the buffer inserted or removed, the level
      const au = {};
      out.audio = au;
      report?.forEach((r) => {
        if (r.kind === 'audio') {
          if (r.type === 'media-source') au.level = r.audioLevel ?? null;
          if (r.type === 'outbound-rtp') au.sentBytes = r.bytesSent ?? 0;
          if (r.type === 'inbound-rtp') Object.assign(au, {
            recvBytes: r.bytesReceived ?? 0, concealed: r.concealedSamples || 0, totalSamples: r.totalSamplesReceived || 0,
            jbDelay: r.jitterBufferDelay || 0, jbCount: r.jitterBufferEmittedCount || 0,
            insDecel: r.insertedSamplesForDeceleration || 0, remAccel: r.removedSamplesForAcceleration || 0,
          });
          return;
        }
        if (r.kind && r.kind !== 'video') return;
        if (r.type === 'media-source') b.captureFps = r.framesPerSecond || 0;
        if (r.type === 'outbound-rtp' || r.type === 'inbound-rtp') Object.assign(b, {
          fps: r.framesPerSecond || 0, width: r.frameWidth || 0, height: r.frameHeight || 0,
          bytes: r.bytesSent ?? r.bytesReceived ?? 0, frames: r.framesSent ?? r.framesReceived ?? 0,
          encoded: r.framesEncoded || 0, decoded: r.framesDecoded || 0, dropped: r.framesDropped || 0,
          packets: r.packetsSent ?? r.packetsReceived ?? 0, lost: r.packetsLost || 0,
          freezes: r.freezeCount || 0, freezeSec: r.totalFreezesDuration || 0, pli: r.pliCount || 0, nack: r.nackCount || 0,
          codecTime: r.totalEncodeTime ?? r.totalDecodeTime ?? 0,
          jbDelay: r.jitterBufferDelay || 0, jbCount: r.jitterBufferEmittedCount || 0,
          // the frame intervals: the sums of the time between frames and of its squares (the display's jitter)
          interTotal: r.totalInterFrameDelay || 0, interSq: r.totalSquaredInterFrameDelay || 0,
          impl: r.encoderImplementation || r.decoderImplementation || '',
          hw: r.powerEfficientEncoder ?? r.powerEfficientDecoder ?? null,
          limit: r.qualityLimitationReason && r.qualityLimitationReason !== 'none' ? r.qualityLimitationReason : '',
        });
      });
      out.browser = b;
    } catch (_) { /* the call is closing */ }
    // PIC-PACE-1: the pace meter of the video that shows the stream (the same callback chain the bridge watch reads),
    // the screen's refresh rate and whether the window is hidden (a hidden window gets no callbacks)
    try {
      if (!own && media && typeof document !== 'undefined') {
        const el = Array.from(document.querySelectorAll('video')).find((v) => v.srcObject === media);
        const w = el ? observeVideo(el) : null;
        if (w?.supported) out.show = w.meter.snapshot();
      }
      probeScreenHz();
      out.hz = screenHz();
      out.hidden = typeof document !== 'undefined' && document.visibilityState === 'hidden';
      out.nominalFps = get(callState).activeStreams.find((x) => x.streamId === streamId)?.fps || null;
    } catch (_) { /* no window object */ }
    try { out.node = await app().CallStreamStats?.(streamId); } catch (_) { /* an older core, or no call */ }
    return out;
  }

  // --- per-person controls & moderation ----------------------------------------------------

  /** Volume of a watched stream's sound, 0..2 (1 = 100%); 0 mutes it. */
  setStreamVolume(streamId, volume) {
    callState.update((s) => ({ ...s, streamVolume: { ...s.streamVolume, [streamId]: volume } }));
    this.applyAllVolumes();
  }

  /** The sound slot of a watched stream, or '' while none plays. */
  soundSlotOf(streamId, $state) {
    return Object.keys($state.slots).find((k) => $state.slots[k].kind === 'streamaudio' && $state.slots[k].streamId === streamId) || '';
  }

  setPeerVolume(peer, volume) {
    callState.update((s) => ({ ...s, peerVolume: { ...s.peerVolume, [peer]: volume } }));
    this.applyAllVolumes();
  }

  toggleLocalMute(peer) {
    callState.update((s) => {
      const localMuted = { ...s.localMuted };
      if (localMuted[peer]) delete localMuted[peer];
      else localMuted[peer] = true;
      return { ...s, localMuted };
    });
    this.applyAllVolumes();
  }

  async reportPeer(peer, reason = 'spam') {
    // muting for ourselves is immediate; the room removes them once enough members agree
    callState.update((s) => ({ ...s, localMuted: { ...s.localMuted, [peer]: true }, reported: { ...s.reported, [peer]: true } }));
    this.applyAllVolumes();
    try {
      await app().ReportCallMember?.(peer, reason);
      this.notify(tr('call.notice.reported'));
    } catch (err) {
      log.warn('call', 'reporting a member failed', errAttrs(err, { peer: short(peer) }));
      this.notify(callErrorMessage(err, tr));
    }
  }

  async switchRelay(streamId) {
    try {
      await app().RequestRelayChange?.(streamId);
      this.notify(tr('call.notice.switching'));
    } catch (err) {
      log.warn('call', 'asking for another relay failed', errAttrs(err, { streamId }));
      this.notify(callErrorMessage(err, tr));
    }
  }

  notify(text) {
    clearTimeout(this.noticeTimer);
    callState.update((s) => ({ ...s, notice: text }));
    this.noticeTimer = setTimeout(() => callState.update((s) => ({ ...s, notice: null })), 4000);
  }

  getCurrentState() {
    return get(callState);
  }
}

// The parts of the service live in the call-*.js files beside this one.
function mix(target, ...parts) {
  for (const part of parts) {
    for (const name of Object.getOwnPropertyNames(part.prototype)) {
      if (name === 'constructor') continue;
      if (name in target.prototype) throw new Error('two parts of the call service have ' + name);
      Object.defineProperty(target.prototype, name, Object.getOwnPropertyDescriptor(part.prototype, name));
    }
  }
}
mix(CallService, CallStats, CallWhisper, CallBridge, CallEvents, CallAudio, CallMic, CallScreen);

export const callService = new CallService();
