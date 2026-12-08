// A part of the call service (call.service.js).
import { get } from 'svelte/store';
import { pcmPlayerSource } from '../pcm-queue.js';
import { on as EventsOn } from '../api.js';
import { tr } from '../i18n/index.js';
import { log, errAttrs } from '../uilog.js';
import { streamErrorMessage } from '../call-errors.js';
import { nativeLimit } from './streamrates.js';
import { app, callState, savePrefs, videoStreams, safeCall } from './call-state.js';
import { applyAudioBitrate, SCREEN_AUDIO_KBPS, applySenderQuality, rateKbps } from './call-sdp.js';

export function audioSettings(track) {
  const s = track.getSettings?.() || {};
  return { soundChannels: s.channelCount, soundRate: s.sampleRate, ownAudioExcluded: s.restrictOwnAudio, echoCancel: s.echoCancellation };
}

// The CallScreen part of CallService: its methods are copied onto the service (call.service.js).
export class CallScreen {
  async loadQualities() {
    try {
      const list = await app().GetStreamQualities?.();
      if (Array.isArray(list) && list.length) callState.update((s) => ({ ...s, qualities: list }));
    } catch (e) { log.warn('call', 'could not read stream qualities, keeping defaults', errAttrs(e)); }
    return get(callState).qualities;
  }

  quality(qid) {
    const s = get(callState);
    return s.qualities.find((q) => q.id === qid) || s.qualities.find((q) => q.fits) || s.qualities[0] ||
      { id: '1080p30', width: 1920, height: 1080, fps: 30, bitrateKbps: 5000 };
  }

  async toggleScreenShare(qualityId = null) {
    if (get(callState).isScreenSharing) return this.stopScreenShare();
    return this.startScreenShare(qualityId);
  }

  /** Whether the app's own capture can be used here, and why not (for the quality menu). */
  async checkNativeScreen() {
    try {
      const info = await app().NativeScreenAvailable?.();
      if (!info) return;
      callState.update((s) => ({ ...s, nativeScreen: { available: !!info.available, reason: info.reason || '' } }));
      if (!info.available) log.info('screen', "the app's own screen capture is not available, the webview shares screens", { reason: info.reason });
    } catch (e) { log.warn('screen', "could not ask whether the app's own capture works", errAttrs(e)); }
  }

  /** 'native' or 'webview': how the next screen is captured; remembered. */
  setScreenCapture(mode) {
    mode = mode === 'webview' ? 'webview' : 'native';
    callState.update((s) => ({ ...s, screenCapture: mode }));
    savePrefs({ screenCaptureMode: mode });
  }

  /** Whether the app's own capture shares the computer's sound with the screen; remembered. */
  setScreenSound(on) {
    callState.update((s) => ({ ...s, screenSound: !!on }));
    savePrefs({ screenSound: !!on });
  }

  /** Moves, resizes, reshapes or hides the camera over a screen; save remembers it. */
  setPip(patch, save = true) {
    callState.update((s) => ({ ...s, pip: { ...s.pip, ...patch } }));
    if (save) savePrefs({ pip: get(callState).pip });
  }

  /** Live thumbnails of the sources the picker shows (JPEG data URLs by ID); [] ends them. */
  async screenPreviews(ids) {
    try { return (await app().GetScreenPreviews?.(ids)) || {}; } catch (_) { return {}; }
  }

  /** Opens the list of monitors and windows; resolves to the chosen one, or null. */
  async pickSource() {
    let sources = [];
    try { sources = (await app().ListScreenSources?.()) || []; } catch (e) { log.warn('screen', 'could not list screens and windows', errAttrs(e)); }
    this.resolvePick?.(null);
    return new Promise((resolve) => {
      this.resolvePick = resolve;
      callState.update((s) => ({ ...s, sourcePicker: { sources } }));
    });
  }

  async refreshSources() {
    if (!get(callState).sourcePicker) return;
    try {
      const sources = (await app().ListScreenSources?.()) || [];
      callState.update((s) => (s.sourcePicker ? { ...s, sourcePicker: { sources } } : s));
    } catch (_) { /* keep the list shown */ }
  }

  /** The picker's answer: a source, or null when it was closed. */
  pickedSource(source) {
    const resolve = this.resolvePick;
    this.resolvePick = null;
    callState.update((s) => ({ ...s, sourcePicker: null }));
    resolve?.(source || null);
  }

  async startScreenShare(qualityId = null) {
    if (!this.pc) return;
    const q = this.quality(qualityId || get(callState).selectedQualityId);
    const streamId = 'screen_' + Date.now();
    const st = get(callState);
    let source = null;
    if (st.nativeScreen.available && st.screenCapture === 'native') {
      source = await this.pickSource();
      if (!source) {
        log.info('screen', 'screen picker closed without choosing', { streamId });
        return;
      }
      if (source.webview) source = null; // the webview's own picker, for a screen with its sound
    }
    callState.update((s) => ({ ...s, streamError: null }));
    log.info('screen', 'starting to share the screen', { streamId, quality: q.id, capture: source ? 'native' : 'webview' });
    try {
      await app().StartStream(streamId, 'screen', q.id); // the core checks upload capacity first
    } catch (err) {
      log.warn('screen', 'the core refused the stream', errAttrs(err, { streamId, quality: q.id }));
      callState.update((s) => ({ ...s, streamError: streamErrorMessage(err, tr) }));
      return;
    }
    if (source) {
      try {
        await app().StartNativeScreen(streamId, source.id, q.id, true);
        const sound = get(callState).screenSound ? await this.startNativeSound(streamId) : false;
        log.info('screen', "sharing the screen with the app's own capture", { streamId, kind: source.kind, width: source.width, height: source.height, fps: q.fps, sound });
        callState.update((s) => ({ ...s, isScreenSharing: true, screenStreamId: streamId, streamQualityId: q.id, screenAudio: sound,
          screenNative: true, screenSource: { kind: source.kind, title: source.title, app: source.app || '' } }));
        return;
      } catch (err) {
        // the webview's capture is slower but works wherever the webview does
        log.warn('screen', "the app's own capture did not start, the webview shares the screen instead", errAttrs(err, { streamId }));
        this.notify(tr('call.notice.nativeFailed'));
      }
    }
    await this.shareViaWebview(streamId, q);
  }

  /** The computer's sound for a screen the app captures: Go sends it as PCM, a worklet plays it
   *  into the screen-sound track, and the webview encodes that as it does a captured tab's. */
  async startNativeSound(streamId) {
    try {
      const ctx = this.ensureAudioContext();
      if (!this.pcmModule) {
        const url = URL.createObjectURL(new Blob([pcmPlayerSource()], { type: 'text/javascript' }));
        this.pcmModule = ctx.audioWorklet.addModule(url);
      }
      await this.pcmModule;
      this.stopScreenPcm();
      const node = new AudioWorkletNode(ctx, 'echofog-pcm', { numberOfInputs: 0, numberOfOutputs: 1, outputChannelCount: [2] });
      const dest = ctx.createMediaStreamDestination();
      dest.channelCount = 2;
      node.connect(dest);
      this.pcm = { node, dest, off: EventsOn('screen:pcm', (b64) => this.onPcm(b64)) };
      await app().StartNativeScreenAudio();
      const track = dest.stream.getAudioTracks()[0];
      track.contentHint = 'music';
      await this.tx.screenAudio?.sender.replaceTrack(track);
      await applyAudioBitrate(this.tx.screenAudio?.sender, SCREEN_AUDIO_KBPS);
      // the sound of a native capture is not known to leave the app's own audio out: whisper waits
      this.sharingSound = true;
      this.screenSoundGuard = 'none';
      this.reportWhisperState();
      return true;
    } catch (err) {
      log.warn('screen', "the screen's sound could not be captured, the screen goes without it", errAttrs(err, { streamId }));
      this.stopScreenPcm();
      this.notify(tr('call.notice.nativeNoSound'));
      return false;
    }
  }

  onPcm(b64) {
    const p = this.pcm;
    if (!p || typeof b64 !== 'string') return;
    const bin = atob(b64);
    const n = bin.length >> 1;
    const f = new Float32Array(n);
    for (let i = 0; i < n; i++) {
      const v = bin.charCodeAt(2 * i) | (bin.charCodeAt(2 * i + 1) << 8);
      f[i] = (v >= 0x8000 ? v - 0x10000 : v) / 32768;
    }
    p.node.port.postMessage(f, [f.buffer]);
  }

  stopScreenPcm() {
    const p = this.pcm;
    this.pcm = null;
    if (p && !this.screen) { this.sharingSound = false; this.reportWhisperState(); }
    if (!p) return;
    p.off?.();
    try { p.node.disconnect(); } catch (_) { /* gone */ }
    p.dest.stream.getTracks().forEach((t) => t.stop());
  }

  async shareViaWebview(streamId, q) {
    // System audio carries the call itself: the voices this app plays would go back to the
    // viewers, who would hear everyone twice. restrictOwnAudio leaves out what this app plays;
    // where the webview cannot do that, echo cancelling takes the call out of the screen's sound
    // instead (it uses what the app plays as its reference), at some cost to music.
    const canExcludeOwn = !!navigator.mediaDevices.getSupportedConstraints?.().restrictOwnAudio;
    try {
      this.screen = await navigator.mediaDevices.getDisplayMedia({
        video: { width: { ideal: q.width }, height: { ideal: q.height }, frameRate: { ideal: q.fps, max: q.fps } },
        // the sound of the screen: the picker offers it as "share system audio" / a tab's audio
        audio: {
          echoCancellation: !canExcludeOwn, noiseSuppression: false, autoGainControl: false,
          channelCount: { ideal: 2 }, sampleRate: { ideal: 48000 },
          restrictOwnAudio: true, suppressLocalAudioPlayback: false,
        },
        systemAudio: 'include',
        windowAudio: 'system',
      });
    } catch (err) {
      await app().StopScreenShare?.(streamId);
      if (err?.name === 'NotAllowedError') {
        log.info('screen', 'screen picker closed without choosing', { streamId });
      } else {
        log.warn('screen', 'screen capture did not start', errAttrs(err, { streamId }));
        callState.update((s) => ({ ...s, streamError: streamErrorMessage(err, tr) }));
      }
      return;
    }
    const track = this.screen.getVideoTracks()[0];
    const mode = get(callState).screenMode;
    track.contentHint = mode === 'detail' ? 'detail' : 'motion';
    track.onended = () => {
      log.info('screen', 'screen capture ended (stopped from the system bar or the window closed)', { streamId });
      this.stopScreenShare();
    };
    try {
      await this.tx.screen.sender.replaceTrack(track);
    } catch (err) {
      log.error('screen', 'could not put the screen into the call', errAttrs(err, { streamId }));
      await this.stopScreenShare();
      callState.update((s) => ({ ...s, streamError: streamErrorMessage(err, tr) }));
      return;
    }
    await applySenderQuality(this.tx.screen.sender, q, mode);
    const vs = track.getSettings?.() || {};
    const sound = this.screen.getAudioTracks()[0] || null;
    let soundGuard = 'none';
    if (sound) {
      sound.contentHint = 'music';
      soundGuard = await this.guardScreenAudio(sound, canExcludeOwn);
      this.sharingSound = true;
      this.screenSoundGuard = soundGuard;
      this.reportWhisperState();
      sound.onended = () => log.info('screen', 'screen sound ended', { streamId });
      try {
        await this.tx.screenAudio?.sender.replaceTrack(sound);
      } catch (err) {
        log.error('screen', 'could not put the screen sound into the call', errAttrs(err, { streamId }));
      }
      await applyAudioBitrate(this.tx.screenAudio?.sender, SCREEN_AUDIO_KBPS);
    } else {
      this.notify(tr('call.notice.noScreenAudio'));
    }
    log.info('screen', 'sharing the screen', {
      streamId, surface: vs.displaySurface, width: vs.width, height: vs.height, fps: vs.frameRate, mode,
      sound: !!sound, soundGuard, ...(sound ? audioSettings(sound) : {}),
    });
    videoStreams.update((v) => ({ ...v, 'local:screen': this.screen }));
    callState.update((s) => ({ ...s, isScreenSharing: true, screenStreamId: streamId, streamQualityId: q.id, screenAudio: !!sound }));
  }

  async stopScreenShare() {
    const id = get(callState).screenStreamId;
    if (get(callState).screenNative) {
      this.stopScreenPcm();
      await safeCall('StopNativeScreen');
    }
    this.screen?.getTracks().forEach((t) => { t.onended = null; t.stop(); });
    this.screen = null;
    this.sharingSound = false;
    this.reportWhisperState();
    try { await this.tx?.screen.sender.replaceTrack(null); } catch (_) { /* closed */ }
    try { await this.tx?.screenAudio?.sender.replaceTrack(null); } catch (_) { /* closed */ }
    if (id) {
      log.info('screen', 'stopped sharing the screen', { streamId: id });
      await safeCall('StopScreenShare', id);
    }
    videoStreams.update((v) => { const n = { ...v }; delete n['local:screen']; return n; });
    callState.update((s) => ({ ...s, isScreenSharing: false, screenAudio: false, screenStreamId: null, streamQualityId: null, streamError: null,
      screenNative: false, screenSource: null, focusedStreamId: s.focusedStreamId === id ? null : s.focusedStreamId }));
  }

  async setStreamQuality(qualityId) {
    callState.update((s) => ({ ...s, selectedQualityId: qualityId }));
    const s = get(callState);
    if (!s.isScreenSharing || !s.screenStreamId) return;
    const q = this.quality(qualityId);
    try {
      await app().UpdateStreamQuality?.(s.screenStreamId, q.id);
    } catch (err) {
      log.warn('screen', 'the core refused the new quality', errAttrs(err, { streamId: s.screenStreamId, quality: q.id }));
      callState.update((c) => ({ ...c, streamError: streamErrorMessage(err, tr) }));
      return;
    }
    if (s.screenNative) {
      // a new size or frame rate needs a new encoder: the capture restarts with it
      try {
        await app().UpdateNativeScreen(q.id);
        log.info('screen', 'stream quality changed', { streamId: s.screenStreamId, quality: q.id, capture: 'native' });
        callState.update((c) => ({ ...c, streamQualityId: q.id, streamError: null }));
      } catch (err) {
        log.warn('screen', "the app's own capture did not restart at the new quality", errAttrs(err, { quality: q.id }));
        await this.stopScreenShare();
        callState.update((c) => ({ ...c, streamError: streamErrorMessage(err, tr) }));
      }
      return;
    }
    const track = this.screen?.getVideoTracks()[0];
    const mode = get(callState).screenMode;
    if (track) {
      track.contentHint = mode === 'detail' ? 'detail' : 'motion';
      await track.applyConstraints({ width: { ideal: q.width }, height: { ideal: q.height }, frameRate: { ideal: q.fps, max: q.fps } })
        .catch((e) => log.warn('screen', 'the capture did not take the new size or frame rate', errAttrs(e, { quality: q.id })));
      log.info('screen', 'stream quality changed', { streamId: s.screenStreamId, quality: q.id });
    }
    await applySenderQuality(this.tx.screen.sender, q, mode);
    callState.update((c) => ({ ...c, streamQualityId: q.id, streamError: null }));
  }

  /** What a shared screen keeps under pressure: 'motion' (smooth) or 'detail' (sharp); applied at
   *  once to a screen being shared, and remembered. */
  async setScreenMode(mode) {
    mode = mode === 'detail' ? 'detail' : 'motion';
    callState.update((s) => ({ ...s, screenMode: mode }));
    savePrefs({ screenMode: mode });
    const s = get(callState);
    const track = this.screen?.getVideoTracks()[0];
    if (!s.isScreenSharing || !track) return;
    track.contentHint = mode === 'detail' ? 'detail' : 'motion';
    await applySenderQuality(this.tx.screen.sender, this.quality(s.streamQualityId), mode);
    log.info('screen', 'screen mode changed', { streamId: s.screenStreamId, mode });
  }

  /** How our shared screen is encoded now: { encoder, hardware, width, height, fps, kbps, limit }
   *  from the browser's own stats; null when nothing is sent. */
  async screenEncoderInfo() {
    if (get(callState).screenNative) {
      const st = await app().NativeScreenStats?.();
      if (!st?.active) return null;
      const before = this.prevNativeStats;
      this.prevNativeStats = st;
      const dt = before ? (st.at - before.at) / 1000 : 0;
      const per = (k) => (dt > 0 ? Math.max(0, Math.round((st[k] - before[k]) / dt)) : 0);
      return { encoder: st.encoder, hardware: st.hardware, width: st.width, height: st.height, fps: per('sent'),
        kbps: dt > 0 ? Math.round(((st.bytes - before.bytes) * 8) / dt / 1000) : 0, limit: nativeLimit(st.lowered) };
    }
    const sender = this.tx?.screen?.sender;
    if (!sender || !this.screen) return null;
    const report = await sender.getStats();
    let info = null;
    report.forEach((r) => {
      if (r.type !== 'outbound-rtp' || r.kind !== 'video') return;
      const before = this.prevEncoderStats;
      info = {
        encoder: r.encoderImplementation || '',
        hardware: r.powerEfficientEncoder === true ? true : r.powerEfficientEncoder === false ? false : null,
        width: r.frameWidth || 0, height: r.frameHeight || 0, fps: Math.round(r.framesPerSecond || 0),
        kbps: rateKbps(r, before), limit: r.qualityLimitationReason && r.qualityLimitationReason !== 'none' ? r.qualityLimitationReason : '',
      };
      this.prevEncoderStats = r;
    });
    return info;
  }

  // The screen's sound must not carry the call back to the viewers. Returns how it is kept out:
  // 'own-audio-excluded', 'echo-cancel', or 'none' when neither worked (the user is told).
  async guardScreenAudio(sound, canExcludeOwn) {
    const st = sound.getSettings?.() || {};
    if (canExcludeOwn && st.restrictOwnAudio !== false) return 'own-audio-excluded';
    if (st.echoCancellation) return 'echo-cancel';
    try {
      await sound.applyConstraints({ echoCancellation: true });
      if (sound.getSettings?.().echoCancellation) {
        log.warn('screen', 'the webview cannot leave its own sound out of the shared audio; echo cancelling it instead');
        return 'echo-cancel';
      }
    } catch (e) {
      log.warn('screen', 'echo cancelling the shared audio failed', errAttrs(e));
    }
    log.warn('screen', 'the call may be heard in the shared audio: neither own-audio exclusion nor echo cancelling is available');
    this.notify(tr('call.notice.screenAudioEcho'));
    return 'none';
  }
}
