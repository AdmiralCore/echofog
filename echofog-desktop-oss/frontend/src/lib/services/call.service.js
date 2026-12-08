import { get } from 'svelte/store';
import { createPace } from '../pace-loop.js';
import { tr } from '../i18n/index.js';
import { log, errAttrs } from '../uilog.js';
import { callTag } from '../calltag.js';
import { callErrorMessage } from '../call-errors.js';
import { createLinkKeeper } from '../medialink.js';
import { createDeferredRetry, createRebuildGate, createNoFrameEscalation, createShowWatch, shownFrames, readInbound } from '../bridgewatch.js';
import { app, callState, freshState, short, speakLevels, videoStreams } from './call-state.js';
import { bridgeOffer, LOCAL_LINES, AUDIO_SLOTS, VIDEO_SLOTS, LOCAL, WHISPER_TX, STREAM_AUDIO_SLOTS, bridgeAnswer, waitIceGathering } from './call-sdp.js';
import { CallStats } from './call-stats.js';
import { CallWhisper } from './call-whisper.js';
import { CallBridge } from './call-bridge.js';
import { CallEvents } from './call-events.js';
import { CallAudio } from './call-audio.js';
import { CallMic } from './call-mic.js';
import { CallScreen } from './call-screen.js';
import { CallCamera } from './call-camera.js';
import { CallWatch } from './call-watch.js';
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
mix(CallService, CallStats, CallWhisper, CallBridge, CallEvents, CallAudio, CallMic, CallScreen, CallCamera, CallWatch);

export const callService = new CallService();
