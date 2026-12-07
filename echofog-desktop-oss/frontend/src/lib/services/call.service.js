import { writable, get } from 'svelte/store';
import { createPace, paceKind } from '../pace-loop.js';
import { pcmPlayerSource } from '../pcm-queue.js';
import { on as EventsOn } from '../api.js';
import { setSink } from '../sounds.js';
import { tr } from '../i18n/index.js';
import { log, errAttrs } from '../uilog.js';
import { callTag } from '../calltag.js';
import { onPhone } from '../platform.js';
import { cameraConstraints, cameraQualityId, cameraProblem, nextFacing, openCamera, putCameraTrack, videoSent, watchSending } from '../phonecamera.js';
import { callErrorMessage, streamErrorMessage } from '../call-errors.js';
import { nativeLimit } from './streamrates.js';
import { observeVideo, screenHz, probeScreenHz } from '../framepace.js';
import { createLinkKeeper } from '../medialink.js';
import { opusVoice, voiceSaveTraffic } from '../voicecbr.js';
import { createShowWatch, shownFrames, createNoFrameEscalation, createRebuildGate, createDeferredRetry, readInbound } from '../bridgewatch.js';
import { rememberCallPeople } from '../stores/callnodes.js';

const PREF = 'echofog.devices';
function loadPrefs() {
  try { return JSON.parse(localStorage.getItem(PREF) || '{}'); } catch (_) { return {}; }
}
function savePrefs(p) {
  try { localStorage.setItem(PREF, JSON.stringify({ ...loadPrefs(), ...p })); } catch (_) { /* private mode */ }
}

// The Go bridge offer has a fixed layout, so tracks are attached with replaceTrack and the
// loopback never renegotiates:
//   m-lines 0..3   UI capture: mic, camera, screen, screen sound (Go receives)
//   then 16 audio  one playback track per remote speaker        (slots a0..a15)
//   then 4 video   one playback track per watched stream        (slots v0..v3)
//   then 4 audio   the sound of each watched stream             (slots s0..s3)
//   then 1 video   our own screen as viewers get it, when the app captures it itself (slot p0)
const LOCAL = { mic: 0, camera: 1, screen: 2, screenAudio: 3 };
const LOCAL_LINES = 4;
const AUDIO_SLOTS = 16;
const VIDEO_SLOTS = 4;
const STREAM_AUDIO_SLOTS = 4;
const PREVIEW_SLOTS = 1;
// The whisper (docs/protocol/v2/vwhisper.md §7.3) takes the last two lines of the bridge's offer, so no other
// line moves: the line the whisper branch of the microphone goes out on, and the track an incoming whisper plays on.
const WHISPER_TX = LOCAL_LINES + AUDIO_SLOTS + VIDEO_SLOTS + STREAM_AUDIO_SLOTS + PREVIEW_SLOTS;
const VOICE_LINES = [LOCAL.mic, WHISPER_TX]; // what goes out as voice: both at a constant bitrate (voicecbr.js)
const WHISPER_MAX_MS = 60_000; // the core owns the limit; this one only keeps the screen honest
const WHISPER_POLL_MS = 400;
// an incoming whisper plays a little louder and brighter than the room's voices: it is "closer"
const WHISPER_GAIN = 1.35;
const WHISPER_SHELF_DB = 3;
// Screen sound is music and films, not speech: stereo and a bitrate Opus sounds clean at.
const SCREEN_AUDIO_KBPS = 160;
const SPEAKING_LEVEL = 0.035;
// the loudness of a voice as the ring of a tile draws it: peer -> 0..1 (rms of 0.25 is full), only while they speak
const LEVEL_FULL = 0.25;
export const speakLevels = writable({});
const AUTO_WATCH_CAMERAS = 3;
// how often the WebRTC numbers go into the log while in a call
const STATS_EVERY_MS = 60_000;

const app = () => window.go?.main?.App || {};

function freshState(prev = {}) {
  return {
    inCall: false,
    connecting: false,
    error: null,
    callId: null,
    self: prev.self || '',
    coordinator: '',
    members: [],
    isMicMuted: false,
    isDeafened: false,
    isScreenSharing: false,
    isCameraOn: false,
    hasMic: true,
    speaking: {},          // peer -> true while their level is above the threshold
    activeStreams: [],     // [{ streamId, broadcaster, mediaType, bitrate, width, height, fps, qualityId }]
    watching: [],          // stream IDs we receive
    focusedStreamId: null, // stream shown large on the stage
    qualities: prev.qualities || [],
    selectedQualityId: prev.selectedQualityId || '1080p60',
    streamQualityId: null,
    streamError: null,
    bridgeRecovering: false, // the window's link to the core is being restored: the tiles say so instead of a frozen picture
    bridgeFailed: false,     // restored three times in a row without success: the person decides (retry)
    slots: {},             // slot -> { kind, peer, streamId }
    peerVolume: prev.peerVolume || {}, // peer -> 0..2 (1 = 100%)
    streamVolume: prev.streamVolume || {}, // stream -> 0..2: the sound of a watched stream
    screenAudio: false,    // our shared screen carries its sound
    localMuted: prev.localMuted || {}, // peer -> true: muted for us only
    reported: {},
    screenStreamId: null,
    cameraStreamId: null,
    cameraFacing: prev.cameraFacing || 'user', // the side a phone's camera faces
    cameraHd: !!prev.cameraHd, // a phone sends 360p, 720p by the user's choice
    cameraProblem: '', // why the camera is not on: denied | busy | none | failed
    devices: prev.devices || { mics: [], cams: [], outs: [] },
    micDeviceId: prev.micDeviceId ?? loadPrefs().mic ?? '',
    camDeviceId: prev.camDeviceId ?? loadPrefs().cam ?? '',
    outDeviceId: prev.outDeviceId ?? loadPrefs().out ?? '',
    // what a shared screen keeps when the encoder is short of time or bitrate: 'motion' its frame
    // rate (games, films), 'detail' its sharpness (text, slides)
    screenMode: prev.screenMode || loadPrefs().screenMode || 'motion',
    // how a screen is captured: 'native' by the app itself on the GPU (Windows; up to the screen's
    // refresh rate), 'webview' by the webview and its picker (slower). Remembered under a new key:
    // the first builds chose the webview for its sound, which the app's own capture now has too.
    screenCapture: prev.screenCapture || loadPrefs().screenCaptureMode || 'native',
    nativeScreen: prev.nativeScreen || { available: false, reason: '' },
    screenNative: false,   // our shared screen goes through the app's own capture
    screenSound: prev.screenSound ?? loadPrefs().screenSound ?? true, // the app's own capture shares the computer's sound
    screenSource: null,    // { kind, title, app } of it
    sourcePicker: null,    // { sources } while the user picks what to share
    // where a broadcaster's camera sits over their screen, for us: shape, place as fractions of the
    // free room, width as a fraction of the tile, or hidden
    pip: prev.pip || { shape: 'rounded', x: 1, y: 1, w: 0.2, hidden: false, ...loadPrefs().pip },
    notice: null,
    whisperTo: '', // the call peer this node whispers to now ('' none)
  };
}

export const callState = writable(freshState());
/** slot -> MediaStream for remote video, plus 'local:screen' / 'local:camera' previews. */
export const videoStreams = writable({});

/** The call ended while a rebuild of the bridge was under way (FREEZE-3c G4). */
class CallEnded extends Error {}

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

  /** Renews the broken loopback to the core: an ICE restart on the same connection, so the tracks and
   *  the call stay. The answer lines are the ones of joinCall. */
  async restartLink(pc) {
    const offer = await app().RestartCallBridge();
    await pc.setRemoteDescription({ type: 'offer', sdp: bridgeOffer(offer) });
    const answer = await pc.createAnswer();
    const first = LOCAL_LINES + AUDIO_SLOTS + VIDEO_SLOTS;
    const streamLines = Array.from({ length: STREAM_AUDIO_SLOTS }, (_, i) => first + i);
    await pc.setLocalDescription({ type: 'answer', sdp: bridgeAnswer(answer.sdp, streamLines) });
    await waitIceGathering(pc, 1000);
    await app().SubmitCallAnswer(pc.localDescription.sdp);
  }

  /** The link failed three times: the tiles say so and the person may try again. */
  bridgeFailed(pc) {
    if (this.pc !== pc) return;
    callState.update((s) => ({ ...s, bridgeRecovering: false, bridgeFailed: true }));
  }

  /** Asks the core for a keyframe of the call's streams when a decoder is stuck (FREEZE-1f). The binding is the
   *  core's: where it does not exist yet this does nothing, and the restart after the second window still comes. */
  requestKeyframe() {
    // each stream this window shows (a tile's data-stream; our own camera is not a stream we decode)
    const ids = new Set();
    for (const el of document.querySelectorAll('[data-stream]')) {
      if (el.dataset.stream && !el.hasAttribute('data-own-camera')) ids.add(el.dataset.stream);
    }
    for (const id of ids) {
      try { app().RequestCallKeyframe?.(id); } catch (_) { /* the core answers no: the restart still comes */ }
    }
  }

  /** The link is up again (the core said so, or the bridge connected): the tiles stop saying it is broken. */
  linkUp() {
    this.link?.up();
    this.stall?.reset(); // the watch re-arms: a link that is up but shows nothing is judged again (FREEZE-1d)
    callState.update((s) => ({ ...s, bridgeRecovering: false, bridgeFailed: false }));
  }

  /**
   * The link to the core did not come back after three tries (STREAM-FREEZE-3): the core makes a new media
   * bridge for the call, and the window answers its offer on a new connection. The call, our sending and
   * the tracks stay: the tracks are moved onto the new connection's senders, and the core asks the keyframes
   * again. If that fails too, the tiles say so and the person may retry.
   */
  rebuildBridge(oldPc) {
    // the rebuild goes through this call's gate: one at a time, a pause before the next, a refused one deferred
    // to the end of the pause, a busy one silent (FREEZE-1d, FREEZE-1e item 1)
    if (this.rebuild) this.rebuild.request(oldPc);
  }

  async rebuildNow(oldPc) {
    if (this.pc !== oldPc) return;
    const gen = this.callGen;
    log.warn('call', 'the link to the core did not come back: rebuilding the media bridge, the call stays');
    callState.update((s) => ({ ...s, bridgeRecovering: true }));
    const tracks = {
      mic: this.tx?.mic?.sender?.track ?? null,
      camera: this.tx?.camera?.sender?.track ?? null,
      screen: this.tx?.screen?.sender?.track ?? null,
      screenAudio: this.tx?.screenAudio?.sender?.track ?? null,
    };
    let pc = null;
    try {
      const offer = await app().RebuildCallBridge();
      if (this.callGen !== gen) throw new CallEnded();
      pc = new RTCPeerConnection({ iceServers: [] });
      this.pc = pc;
      pc.ontrack = (ev) => this.onTrack(ev);
      this.watchConnection(pc);
      await pc.setRemoteDescription({ type: 'offer', sdp: bridgeOffer(offer) });
      if (this.callGen !== gen) throw new CallEnded();
      const t = pc.getTransceivers();
      if (t.length < LOCAL_LINES + AUDIO_SLOTS + VIDEO_SLOTS) throw new Error(tr('call.err.bridge'));
      this.tx = { mic: t[LOCAL.mic], camera: t[LOCAL.camera], screen: t[LOCAL.screen], screenAudio: t[LOCAL.screenAudio] };
      for (const role of ['mic', 'camera', 'screen', 'screenAudio']) {
        this.tx[role].direction = 'sendonly';
        if (tracks[role]) await this.tx[role].sender.replaceTrack(tracks[role]);
        if (this.callGen !== gen) throw new CallEnded();
      }
      // the new senders get the settings the old ones had: the camera's quality and the shared screen's (G5)
      if (tracks.camera && this.cameraQ) await applySenderQuality(this.tx.camera.sender, this.cameraQ);
      if (tracks.screen) {
        const s = get(callState);
        await applySenderQuality(this.tx.screen.sender, this.quality(s.streamQualityId), s.screenMode || '');
      }
      this.whisperTx = t.length > WHISPER_TX ? t[WHISPER_TX] : null;
      if (this.whisperTx) this.whisperTx.direction = 'sendonly';
      // the whisper line is the new connection's too: the clone of the microphone goes onto it again, and a
      // whisper that was on stays on (STREAM-FREEZE-3b)
      const wasOn = !!this.whisperTrack?.enabled;
      await this.openWhisperBranch();
      if (this.whisperTrack) this.whisperTrack.enabled = wasOn;
      try { app().SetWhisperLine?.(!!this.whisperTrack); } catch (_) { /* no core */ }
      const answer = await pc.createAnswer();
      const first = LOCAL_LINES + AUDIO_SLOTS + VIDEO_SLOTS;
      const streamLines = Array.from({ length: STREAM_AUDIO_SLOTS }, (_, i) => first + i);
      await pc.setLocalDescription({ type: 'answer', sdp: bridgeAnswer(answer.sdp, streamLines) });
      await waitIceGathering(pc, 1500);
      await app().SubmitCallAnswer(pc.localDescription.sdp);
      if (this.callGen !== gen) throw new CallEnded();
      oldPc.close();
      this.link = createLinkKeeper({ restart: () => this.restartLink(pc), alive: () => this.pc === pc, log, onFailed: () => this.rebuildBridge(pc) });
      this.noFrame = createNoFrameEscalation({ onEscalate: () => { if (this.pc === pc) this.rebuildBridge(pc); } });
      this.stall = createShowWatch({ readShown: async () => shownFrames(), readState: () => pc.connectionState, readStats: () => readInbound(pc), onProgress: () => { this.noFrame?.progressed(); this.rebuild?.cancel(); }, onStuck: () => { if (this.pc === pc) { log.warn("call", "the decoder is stuck: asking for a keyframe"); this.requestKeyframe(); } }, paused: () => typeof document !== "undefined" && document.hidden === true, onStall: () => { if (this.pc === pc && !this.noFrame?.stalled()) this.link?.lost(); } });
      log.info('call', 'the media bridge was rebuilt', { ice: pc.iceConnectionState });
      callState.update((s) => ({ ...s, bridgeRecovering: false, bridgeFailed: false }));
    } catch (err) {
      // the call ended while the bridge was being rebuilt: the new connection is closed, nothing is put back
      if (err instanceof CallEnded || this.callGen !== gen) {
        try { pc?.close(); } catch (_) { /* closed already */ }
        return;
      }
      log.error('call', 'rebuilding the media bridge failed', errAttrs(err));
      try { pc?.close(); } catch (_) { /* closed already */ }
      this.pc = oldPc;
      this.bridgeFailed(oldPc);
    }
  }

  /** The person pressed retry on a failed link. Recovering is shown only while tries really run: a retry that
   *  starts none must not leave a spinner for ever (FREEZE-1b F3). */
  retryBridge() {
    const started = this.link ? this.link.retry() : false;
    callState.update((s) => ({ ...s, bridgeFailed: false, bridgeRecovering: started }));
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

  // --- events from the Go core -----------------------------------------------------------

  ensureEvents() {
    if (this.eventsReady || !window.runtime) return;
    this.eventsReady = true;
    EventsOn('call:media_slot', (ev) => this.onSlot(ev));
    // the core notices a broken loopback first, often long before the page does
    EventsOn('call:media_link', ({ up } = {}) => (up ? this.linkUp() : this.link?.lost()));
    EventsOn('call:roster', (r) => this.applyRoster(r));
    // the host: the window went behind others, or the camera cannot be kept: the call goes on without a picture
    EventsOn('call:camera_off', () => { if (get(callState).isCameraOn) this.stopCamera(); });
    EventsOn('call:camera_denied', () => callState.update((s) => ({ ...s, cameraProblem: 'denied' })));
    // the phone lost events: the roster and the slots as the core holds them now
    EventsOn('call:resync', ({ roster, slots } = {}) => {
      if (!this.pc) return;
      this.applyRoster(roster);
      (slots || []).forEach((ev) => this.onSlot(ev));
    });
    EventsOn('call:stream_announced', (st) => this.onStreamAnnounced(st));
    EventsOn('call:stream_closed', ({ streamId }) => { log.info('call', 'stream closed', { streamId }); this.onStreamClosed(streamId); });
    EventsOn('call:active_speaker', ({ speaker, speaking }) => {
      // network VAD is a fallback for peers whose audio we do not play (e.g. deafened)
      if (!get(callState).isDeafened) return;
      callState.update((s) => ({ ...s, speaking: { ...s.speaking, [speaker]: speaking || undefined } }));
    });
    EventsOn('screen:native_ended', ({ streamId, reason } = {}) => {
      if (!streamId || get(callState).screenStreamId !== streamId) return;
      log.warn('screen', "the app's own screen capture ended by itself", { streamId, reason });
      this.stopScreenShare().then(() => this.notify(/monitor/.test(reason || '') ? tr('call.notice.sharedMonitorGone') : /closed/.test(reason || '') ? tr('call.notice.sharedWindowClosed') : tr('call.notice.nativeEnded')));
    });
    EventsOn('screen:native_minimized', ({ streamId, minimized } = {}) => {
      if (!streamId || get(callState).screenStreamId !== streamId) return;
      this.notify(minimized ? tr('call.notice.sharedWindowMinimized') : tr('call.notice.sharedWindowShown'));
    });
    EventsOn('call:kicked', () => {
      log.warn('call', 'removed from the call by the room');
      this.leaveCall().then(() => this.notify(tr('call.notice.removed')));
    });
  }

  async syncFromCore() {
    try {
      const [roster, slots] = await Promise.all([app().GetCallRoster?.(), app().GetCallSlots?.()]);
      if (roster) this.applyRoster(roster);
      (slots || []).forEach((ev) => this.onSlot(ev));
    } catch (e) { log.warn('call', 'could not read the roster and slots from the core', errAttrs(e)); }
  }

  applyRoster(r) {
    if (!r || !r.callId) return;
    const before = get(callState).members.length;
    const after = (r.members || []).length;
    if (before !== after) log.info('call', 'members changed', { from: before, to: after, coordinator: short(r.coordinator) });
    rememberCallPeople(r.people, r.unknown);
    callState.update((s) => ({ ...s, self: r.self || s.self, coordinator: r.coordinator, members: r.members || [] }));
  }

  onSlot(ev) {
    if (!ev?.slot) return;
    log.debug('call', ev.active ? 'playback slot taken' : 'playback slot freed', { slot: ev.slot, kind: ev.kind, peer: short(ev.peer), streamId: ev.streamId });
    callState.update((s) => {
      const slots = { ...s.slots };
      if (ev.active) slots[ev.slot] = { kind: ev.kind, peer: ev.peer, streamId: ev.streamId };
      else delete slots[ev.slot];
      return { ...s, slots };
    });
    if (ev.kind === 'audio' || ev.kind === 'streamaudio') this.applyVolume(ev.slot);
  }

  onStreamAnnounced(st) {
    if (!st?.streamId) return;
    const s = get(callState);
    const known = s.activeStreams.some((x) => x.streamId === st.streamId);
    callState.update((c) => ({
      ...c,
      activeStreams: [...c.activeStreams.filter((x) => x.streamId !== st.streamId), st],
    }));
    const mine = st.broadcaster === s.self;
    if (!known) log.info('call', 'stream announced', { streamId: st.streamId, kind: st.mediaType, by: short(st.broadcaster), quality: st.qualityId, mine });
    if (!known && !mine && st.mediaType === 'camera') {
      const cams = s.watching.filter((id) => s.activeStreams.find((x) => x.streamId === id)?.mediaType === 'camera');
      if (cams.length < AUTO_WATCH_CAMERAS) this.watchStream(st.streamId);
    }
  }

  onStreamClosed(streamId) {
    callState.update((s) => ({
      ...s,
      activeStreams: s.activeStreams.filter((x) => x.streamId !== streamId),
      watching: s.watching.filter((id) => id !== streamId),
      focusedStreamId: s.focusedStreamId === streamId ? null : s.focusedStreamId,
    }));
  }

  // --- remote media ----------------------------------------------------------------------

  slotOf(ev) {
    const sid = ev.streams?.[0]?.id || '';
    if (sid.startsWith('efslot-')) return sid.slice(7);
    const idx = this.pc.getTransceivers().indexOf(ev.transceiver);
    const v0 = LOCAL_LINES + AUDIO_SLOTS;
    const s0 = v0 + VIDEO_SLOTS;
    if (idx >= LOCAL_LINES && idx < v0) return 'a' + (idx - LOCAL_LINES);
    if (idx >= v0 && idx < s0) return 'v' + (idx - v0);
    if (idx >= s0 && idx < s0 + STREAM_AUDIO_SLOTS) return 's' + (idx - s0);
    const p0 = s0 + STREAM_AUDIO_SLOTS;
    if (idx >= p0 && idx < p0 + PREVIEW_SLOTS) return 'p' + (idx - p0);
    if (idx === WHISPER_TX + 1) return 'w0';
    return '';
  }

  onTrack(ev) {
    const slot = this.slotOf(ev);
    if (!slot) {
      log.warn('call', 'a track arrived on a line with no slot', { kind: ev.track?.kind, stream: ev.streams?.[0]?.id, line: this.pc?.getTransceivers().indexOf(ev.transceiver) });
      return;
    }
    // tracks end by themselves while in the call only when the bridge drops them; leaving ends all
    ev.track.onended = () => { if (this.pc) log.info('call', 'remote track ended', { slot, kind: ev.track.kind }); };
    const stream = ev.streams?.[0] || new MediaStream([ev.track]);
    const kind = paceKind(slot, ev.track.kind); // our own preview goes at once
    if (kind) { this.pace.add(ev.receiver, kind, slot); this.pace.start(); }
    if (slot === 'w0') {
      this.attachWhisper(stream);
    } else if (ev.track.kind === 'audio') {
      this.attachAudio(slot, stream);
    } else {
      videoStreams.update((v) => ({ ...v, [slot]: stream }));
    }
  }

  ensureAudioContext() {
    if (!this.audioCtx) {
      const Ctx = window.AudioContext || window.webkitAudioContext;
      this.audioCtx = new Ctx({ latencyHint: 'interactive', sampleRate: 48000 });
      const out = get(callState).outDeviceId;
      if (out && typeof this.audioCtx.setSinkId === 'function') {
        this.audioCtx.setSinkId(out).catch((e) => log.warn('call', 'the chosen speakers are not available, playing on the default ones', errAttrs(e)));
      }
      this.audioCtx.onstatechange = () => {
        const st = this.audioCtx?.state;
        if (st && st !== 'running') log.warn('call', 'audio output stopped', { state: st });
      };
    }
    if (this.audioCtx.state === 'suspended') this.audioCtx.resume().catch((e) => log.warn('call', 'audio output could not resume', errAttrs(e)));
    return this.audioCtx;
  }

  /** Where remote voices play: an output device id, '' for the system default. */
  async setOutputDevice(deviceId) {
    callState.update((s) => ({ ...s, outDeviceId: deviceId }));
    savePrefs({ out: deviceId });
    const ctx = this.ensureAudioContext();
    if (typeof ctx.setSinkId === 'function') {
      try { await ctx.setSinkId(deviceId || ''); } catch (e) { log.warn('call', 'switching speakers failed', errAttrs(e)); this.notify(String(e?.message || e)); }
    } else {
      this.notify(tr('call.notice.noSink'));
    }
    setSink(deviceId);
  }

  // --- whisper (docs/protocol/v2/vwhisper.md) ---------------------------------------------

  /** The whisper branch: a clone of the microphone track (its own `enabled`), on the line the bridge made for it. */
  async openWhisperBranch() {
    this.closeWhisperBranch();
    const mt = this.mic?.getAudioTracks()[0];
    if (!mt || !this.whisperTx) return;
    try {
      this.whisperTrack = mt.clone();
      this.whisperTrack.enabled = false;
      await this.whisperTx.sender.replaceTrack(this.whisperTrack);
    } catch (e) {
      log.warn('call', 'the whisper line did not open', errAttrs(e));
      this.closeWhisperBranch();
    }
  }

  closeWhisperBranch() {
    const old = this.whisperTrack;
    this.whisperTrack = null;
    if (old) { try { old.stop(); } catch (_) { /* gone */ } }
  }

  closeWhisper() {
    this.closeWhisperBranch();
    const p = this.whisperPlay;
    this.whisperPlay = null;
    if (p) { try { p.el.srcObject = null; p.source.disconnect(); } catch (_) { /* gone */ } }
    this.whisperTx = null;
  }

  /** Whisper is possible: the call is up, the line is there, the core can do it. */
  canWhisper() {
    return !!(this.pc && this.whisperTrack && app().StartWhisper);
  }

  /**
   * Starts a whisper to a member (its call peer). The core silences the room's microphone before this returns;
   * only then does the whisper branch open. Returns '' or a line for the user.
   */
  async startWhisper(peer) {
    const s = get(callState);
    if (this.whispering) return '';
    if (!this.canWhisper()) return tr('call.whisper.unavailable');
    if (s.isMicMuted || s.isDeafened) return tr('call.whisper.muted');
    if (!peer || peer === s.self) return '';
    try {
      await app().StartWhisper(peer);
    } catch (e) {
      log.info('call', 'a whisper did not start', errAttrs(e));
      return tr('call.whisper.cannot');
    }
    this.whispering = true;
    this.lastSelfSpeaking = false;
    app().SetVADState?.(false, 0);
    const room = this.mic?.getAudioTracks()[0];
    if (room) room.enabled = false;
    if (this.whisperTrack) this.whisperTrack.enabled = true;
    callState.update((c) => ({ ...c, whisperTo: peer, speaking: { ...c.speaking, [c.self]: false } }));
    clearTimeout(this.whisperTimer);
    this.whisperTimer = setTimeout(() => this.stopWhisper(), WHISPER_MAX_MS);
    clearInterval(this.whisperPoll);
    // the core ends a whisper by itself (the 60 s limit, the target left): the screen follows
    this.whisperPoll = setInterval(async () => {
      try { if (this.whispering && !(await app().WhisperActive?.())) this.stopWhisper(); } catch (_) { /* the core is gone */ }
    }, WHISPER_POLL_MS);
    return '';
  }

  /** Ends the whisper: the whisper branch closes, the core returns the room's microphone, then the track does. */
  async stopWhisper() {
    if (!this.whispering) return;
    this.whispering = false;
    clearTimeout(this.whisperTimer);
    clearInterval(this.whisperPoll);
    if (this.whisperTrack) this.whisperTrack.enabled = false;
    try { await app().StopWhisper?.(); } catch (_) { /* the core ended it already */ }
    const room = this.mic?.getAudioTracks()[0];
    if (room) room.enabled = !get(callState).isMicMuted;
    callState.update((c) => ({ ...c, whisperTo: '' }));
  }

  /** An incoming whisper plays in the same audio graph as the voices of the room, but not as one of them. */
  attachWhisper(stream) {
    const ctx = this.ensureAudioContext();
    const prev = this.whisperPlay;
    if (prev) { try { prev.source.disconnect(); } catch (_) { /* gone */ } }
    const el = prev?.el || new Audio();
    el.muted = true;
    el.srcObject = stream;
    el.play().catch((e) => log.warn('call', 'the whisper track did not start', errAttrs(e)));
    const source = ctx.createMediaStreamSource(stream);
    const shelf = ctx.createBiquadFilter();
    shelf.type = 'highshelf';
    shelf.frequency.value = 3000;
    shelf.gain.value = WHISPER_SHELF_DB;
    const gain = ctx.createGain();
    source.connect(shelf).connect(gain);
    if (!this.muteOutput) gain.connect(ctx.destination);
    this.whisperPlay = { el, source, gain };
    this.applyWhisperVolume();
  }

  applyWhisperVolume() {
    const p = this.whisperPlay;
    if (p) p.gain.gain.value = get(callState).isDeafened ? 0 : WHISPER_GAIN;
  }

  /** Tells the core what only the screen knows: a shared sound, how it keeps the app's audio out, and deafening. */
  reportWhisperState() {
    try { app().SetWhisperReceiveState?.(this.sharingSound, this.screenSoundGuard, get(callState).isDeafened); } catch (_) { /* no core */ }
  }

  // One graph per speaker: source -> gain (per-person volume, up to 200%) -> analyser -> out.
  attachAudio(slot, stream) {
    const ctx = this.ensureAudioContext();
    const prev = this.audioSlots.get(slot);
    if (prev) { try { prev.source.disconnect(); } catch (_) { /* gone */ } }
    // Chrome only pulls remote WebRTC audio into WebAudio while a media element plays it.
    const el = prev?.el || new Audio();
    el.muted = true;
    el.srcObject = stream;
    el.play().catch((e) => log.warn('call', 'remote audio did not start', errAttrs(e, { slot })));
    const source = ctx.createMediaStreamSource(stream);
    const gain = ctx.createGain();
    const analyser = ctx.createAnalyser();
    analyser.fftSize = 512;
    source.connect(gain).connect(analyser);
    if (!this.muteOutput) analyser.connect(ctx.destination);
    this.audioSlots.set(slot, { el, source, gain, analyser, data: new Float32Array(analyser.fftSize) });
    this.applyVolume(slot);
  }

  applyVolume(slot) {
    const a = this.audioSlots.get(slot);
    if (!a) return;
    const s = get(callState);
    const info = s.slots[slot];
    let v;
    if (slot.startsWith('s')) {
      // a stream's sound has its own volume, apart from its broadcaster's voice
      v = info?.streamId ? (s.streamVolume[info.streamId] ?? 1) : 0;
      if (s.isDeafened) v = 0;
    } else {
      const peer = info?.peer;
      v = peer ? (s.peerVolume[peer] ?? 1) : 1;
      if (s.isDeafened || (peer && s.localMuted[peer])) v = 0;
    }
    a.gain.gain.setTargetAtTime(v, this.audioCtx.currentTime, 0.02);
  }

  applyAllVolumes() {
    for (const slot of this.audioSlots.keys()) this.applyVolume(slot);
  }

  startLevelMonitor() {
    const ctx = this.ensureAudioContext();
    if (this.mic) {
      const an = ctx.createAnalyser();
      an.fftSize = 512;
      ctx.createMediaStreamSource(this.mic).connect(an);
      this.selfAnalyser = { analyser: an, data: new Float32Array(an.fftSize) };
    }
    clearInterval(this.levelTimer);
    this.levelTimer = setInterval(() => this.sampleLevels(), 100);
  }

  sampleLevels() {
    const s = get(callState);
    const speaking = {};
    const levels = {};
    for (const [slot, a] of this.audioSlots) {
      if (slot.startsWith('s')) continue; // a playing film is not somebody speaking
      const peer = s.slots[slot]?.peer;
      if (!peer || s.localMuted[peer] || s.isDeafened) continue;
      const v = rms(a.analyser, a.data);
      if (v > SPEAKING_LEVEL) { speaking[peer] = true; levels[peer] = levelStep(v); }
    }
    if (this.selfAnalyser && s.self) {
      const mine = rms(this.selfAnalyser.analyser, this.selfAnalyser.data);
      // while whispering the microphone is the whisper's, not the room's: no sign of speech reaches the room
      const talking = !s.isMicMuted && !this.whispering && mine > SPEAKING_LEVEL;
      if (talking) { speaking[s.self] = true; levels[s.self] = levelStep(mine); }
      if (talking !== this.lastSelfSpeaking) {
        this.lastSelfSpeaking = talking;
        app().SetVADState?.(talking, 0);
      }
    }
    if (s.isDeafened) return; // keep network VAD values
    // the levels are told to the tiles only when one moved by a step (5 %), so a steady voice costs nothing
    const before = get(speakLevels);
    const bk = Object.keys(before);
    const lk = Object.keys(levels);
    if (bk.length !== lk.length || lk.some((k) => before[k] !== levels[k])) speakLevels.set(levels);
    const prev = s.speaking;
    const same = Object.keys(prev).length === Object.keys(speaking).length && Object.keys(speaking).every((k) => prev[k]);
    if (!same) callState.update((c) => ({ ...c, speaking }));
  }

  // --- local capture ---------------------------------------------------------------------

  async openMic() {
    const { micDeviceId } = get(callState);
    return navigator.mediaDevices.getUserMedia({
      audio: {
        deviceId: micDeviceId ? { exact: micDeviceId } : undefined,
        echoCancellation: true,
        noiseSuppression: true,
        autoGainControl: true,
      },
      video: false,
    });
  }

  toggleMic() {
    if (this.whispering) this.stopWhisper();
    const s = get(callState);
    const track = this.mic?.getAudioTracks()[0];
    if (!track) {
      this.notify(tr('call.notice.noMic'));
      return;
    }
    const muted = !s.isMicMuted;
    track.enabled = !muted;
    // un-muting while deafened also undeafens, like Discord
    const isDeafened = muted ? s.isDeafened : false;
    callState.update((c) => ({ ...c, isMicMuted: muted, isDeafened }));
    if (!isDeafened) this.applyAllVolumes();
    app().SetMicMuted?.(muted);
    if (muted) app().SetVADState?.(false, 0);
  }

  // Deafen silences everyone and the mic; undeafen restores the mic as it was (Discord-style).
  toggleDeafen() {
    const s = get(callState);
    const deaf = !s.isDeafened;
    let micMuted;
    if (deaf) {
      this.micMutedBeforeDeafen = s.isMicMuted;
      micMuted = true;
    } else {
      micMuted = this.micMutedBeforeDeafen ?? false;
    }
    const track = this.mic?.getAudioTracks()[0];
    if (!track) micMuted = true;
    else track.enabled = !micMuted;
    app().SetMicMuted?.(micMuted);
    if (micMuted) app().SetVADState?.(false, 0);
    if (deaf) this.stopWhisper();
    callState.update((c) => ({ ...c, isDeafened: deaf, isMicMuted: micMuted, speaking: {} }));
    this.applyAllVolumes();
    this.applyWhisperVolume();
    this.reportWhisperState();
  }

  async setMicDevice(deviceId) {
    callState.update((s) => ({ ...s, micDeviceId: deviceId }));
    savePrefs({ mic: deviceId });
    if (!this.pc) return;
    const next = await this.openMic().catch((e) => {
      log.warn('call', 'the chosen microphone did not open', errAttrs(e));
      this.notify(String(e?.message || e));
      return null;
    });
    if (!next) return;
    const track = next.getAudioTracks()[0];
    track.enabled = !get(callState).isMicMuted;
    try {
      await this.tx.mic.sender.replaceTrack(track);
    } catch (e) {
      log.error('call', 'could not switch the microphone in the call', errAttrs(e));
      next.getTracks().forEach((t) => t.stop());
      return;
    }
    track.onended = () => log.warn('call', 'microphone stopped (unplugged or taken by the system)');
    log.info('call', 'microphone switched', { label: track.label });
    await this.stopWhisper();
    this.mic?.getTracks().forEach((t) => t.stop());
    this.mic = next;
    await this.openWhisperBranch();
    this.startLevelMonitor();
    callState.update((s) => ({ ...s, hasMic: true }));
  }

  async setCameraDevice(deviceId) {
    callState.update((s) => ({ ...s, camDeviceId: deviceId }));
    savePrefs({ cam: deviceId });
    if (get(callState).isCameraOn) {
      await this.stopCamera();
      await this.startCamera();
    }
  }

  async refreshDevices() {
    try {
      const list = await navigator.mediaDevices.enumerateDevices();
      callState.update((s) => ({
        ...s,
        devices: {
          mics: list.filter((d) => d.kind === 'audioinput').map((d, i) => ({ id: d.deviceId, label: d.label || tr('call.dev.mic', { n: i + 1 }) })),
          cams: list.filter((d) => d.kind === 'videoinput').map((d, i) => ({ id: d.deviceId, label: d.label || tr('call.dev.cam', { n: i + 1 }) })),
          outs: list.filter((d) => d.kind === 'audiooutput').map((d, i) => ({ id: d.deviceId, label: d.label || tr('call.dev.out', { n: i + 1 }) })),
        },
      }));
    } catch (e) { log.warn('call', 'could not list media devices', errAttrs(e)); }
  }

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

  // Go relays never transcode, so every broadcaster sends H264, which every viewer decodes.
  preferH264(transceiver) {
    try {
      const caps = RTCRtpSender.getCapabilities('video');
      if (!caps) return;
      // High profile before Main before Baseline: same bitrate, noticeably more detail
      const rank = (c) => { const p = /profile-level-id=(..)/i.exec(c.sdpFmtpLine || '')?.[1]?.toLowerCase(); return p === '64' ? 0 : p === '4d' ? 1 : 2; };
      const h264 = caps.codecs.filter((c) => c.mimeType === 'video/H264').sort((a, b) => rank(a) - rank(b));
      if (h264.length) transceiver.setCodecPreferences(h264);
      else log.warn('call', 'this webview offers no H264: video will not reach viewers');
    } catch (e) {
      log.warn('call', 'codec preference skipped', errAttrs(e));
    }
  }

  // --- diagnostics -------------------------------------------------------------------------

  // The loopback to the Go bridge should never fail; when it does, nothing reaches anybody.
  watchConnection(pc) {
    pc.onconnectionstatechange = () => {
      const st = pc.connectionState;
      if (st === 'failed' || st === 'disconnected') {
        log.error('call', 'connection to the local media bridge ' + st, { ice: pc.iceConnectionState });
        this.logStats('at bridge ' + st).catch(() => {});
        if (this.pc === pc) {
          callState.update((s) => ({ ...s, bridgeRecovering: !s.bridgeFailed }));
          this.link?.lost();
        }
      } else {
        log.info('call', 'media bridge ' + st);
        if (st === 'connected' && this.pc === pc) this.linkUp();
      }
    };
    pc.onicecandidateerror = (ev) => log.warn('call', 'ICE candidate error', { code: ev.errorCode, text: ev.errorText });
  }

  // Once a minute (and when leaving): what the browser sends and receives, so a frozen stream,
  // lost packets or an encoder held back by the CPU show up in the log.
  startStatsLog() {
    clearInterval(this.statsTimer);
    this.prevStats = {};
    this.statsTimer = setInterval(() => this.logStats('periodic').catch(() => {}), STATS_EVERY_MS);
  }

  async logStats(when) {
    const pc = this.pc;
    if (!pc) return;
    const report = await pc.getStats();
    const prev = this.prevStats || {};
    const now = {};
    const out = [];
    const inn = [];
    let lost = 0;
    report.forEach((r) => {
      if (r.type === 'outbound-rtp' && r.bytesSent > 0) {
        now[r.id] = r;
        const limit = r.qualityLimitationReason && r.qualityLimitationReason !== 'none' ? r.qualityLimitationReason : '';
        const enc = r.kind === 'video' && r.encoderImplementation ? ` enc:${r.encoderImplementation}${r.powerEfficientEncoder ? '(hw)' : ''}` : '';
        out.push(`${r.kind}${r.frameWidth ? ` ${r.frameWidth}x${r.frameHeight}@${Math.round(r.framesPerSecond || 0)}` : ''} ${rateKbps(r, prev[r.id])}kbps${enc}${limit ? ' limited:' + limit : ''}`);
        if (limit && prev[r.id]?.qualityLimitationReason !== r.qualityLimitationReason) {
          log.warn('call', 'our ' + r.kind + ' is held back', { by: limit, width: r.frameWidth, height: r.frameHeight, fps: r.framesPerSecond });
        }
      }
      if (r.type === 'inbound-rtp' && r.bytesReceived > 0) {
        now[r.id] = r;
        lost += r.packetsLost || 0;
        inn.push(`${r.kind} ${rateKbps(r, prev[r.id])}kbps lost:${r.packetsLost || 0}` +
          (r.kind === 'video' ? ` ${r.frameWidth || 0}x${r.frameHeight || 0}@${Math.round(r.framesPerSecond || 0)} dropped:${r.framesDropped || 0} freezes:${r.freezeCount || 0}` : ''));
      }
    });
    this.prevStats = now;
    log.info('call', 'media stats ' + when, { state: pc.connectionState, sending: out.join(' | ') || 'nothing', receiving: inn.join(' | ') || 'nothing', lost });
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

  getCurrentState() {
    return get(callState);
  }
}

async function safeCall(method, ...args) {
  try {
    return await app()[method]?.(...args);
  } catch (e) {
    log.warn('call', 'call to the core failed', errAttrs(e, { method }));
    return undefined;
  }
}

const short = (id) => (id ? String(id).slice(0, 12) : '');

function audioSettings(track) {
  const s = track.getSettings?.() || {};
  return { soundChannels: s.channelCount, soundRate: s.sampleRate, ownAudioExcluded: s.restrictOwnAudio, echoCancel: s.echoCancellation };
}

function rateKbps(r, before) {
  const bytes = r.bytesSent ?? r.bytesReceived ?? 0;
  const prevBytes = before ? (before.bytesSent ?? before.bytesReceived ?? 0) : 0;
  const dt = before ? (r.timestamp - before.timestamp) / 1000 : 0;
  return dt > 0 ? Math.round(((bytes - prevBytes) * 8) / dt / 1000) : 0;
}

/** A voice level in steps of 5 % (0.05..1) for the ring of a tile. */
function levelStep(v) {
  return Math.max(0.05, Math.min(1, Math.round((v / LEVEL_FULL) * 20) / 20));
}

function rms(analyser, data) {
  analyser.getFloatTimeDomainData(data);
  let sum = 0;
  for (let i = 0; i < data.length; i++) sum += data[i] * data[i];
  return Math.sqrt(sum / data.length);
}

// What gives way when the encoder is short of time or bitrate. A screen in 'detail' mode gives up
// frame rate and keeps its resolution (blurred text is worse than a lower frame rate); in 'motion'
// mode, and a camera at 60 fps, it keeps moving and loses detail instead.
async function applySenderQuality(sender, quality, screenMode = '') {
  if (!sender) return;
  try {
    const params = sender.getParameters();
    if (!params.encodings || !params.encodings.length) params.encodings = [{}];
    params.encodings[0].maxBitrate = quality.bitrateKbps * 1000;
    params.encodings[0].maxFramerate = quality.fps;
    params.encodings[0].scaleResolutionDownBy = 1;
    params.degradationPreference = screenMode === 'detail' ? 'maintain-resolution'
      : screenMode === 'motion' || quality.fps >= 60 ? 'maintain-framerate' : 'balanced';
    await sender.setParameters(params);
  } catch (e) {
    log.warn('call', 'could not set the video bitrate and frame rate', errAttrs(e, { quality: quality.id }));
  }
}

async function applyAudioBitrate(sender, kbps) {
  if (!sender) return;
  try {
    const params = sender.getParameters();
    if (!params.encodings || !params.encodings.length) params.encodings = [{}];
    params.encodings[0].maxBitrate = kbps * 1000;
    params.encodings[0].priority = 'high';
    await sender.setParameters(params);
  } catch (e) {
    log.warn('call', 'could not set the audio bitrate', errAttrs(e, { kbps }));
  }
}

// The answer says the same of the microphone as the offer: the core reads there whether the voice is constant.
function bridgeAnswer(sdp, streamLines) {
  return opusVoice(opusStereo(sdp, streamLines), VOICE_LINES, get(voiceSaveTraffic));
}

// The bridge's offer as the window takes it: the screen's sound in stereo, the voice at a constant bitrate.
function bridgeOffer(sdp) {
  return opusVoice(opusStereo(sdp, [LOCAL.screenAudio]), VOICE_LINES, get(voiceSaveTraffic));
}

// opusStereo marks Opus as stereo with a music bitrate on the given m-lines (0-based): in an
// offer that makes the browser send stereo, in our answer it makes the browser decode stereo.
export function opusStereo(sdp, lines) {
  const parts = sdp.split(/\r\n(?=m=)/);
  const want = new Set(lines.map((i) => i + 1)); // parts[0] is the session part
  for (let i = 1; i < parts.length; i++) {
    if (!want.has(i)) continue;
    const pt = /a=rtpmap:(\d+) opus\/48000/i.exec(parts[i])?.[1];
    if (!pt) continue;
    parts[i] = parts[i].replace(new RegExp('a=fmtp:' + pt + ' ([^\\r\\n]*)'), (line, params) => {
      let out = params;
      for (const [k, v] of [['stereo', '1'], ['sprop-stereo', '1'], ['maxaveragebitrate', String(SCREEN_AUDIO_KBPS * 1000)]]) {
        if (!new RegExp('(^|;)\\s*' + k + '=').test(out)) out += ';' + k + '=' + v;
      }
      return 'a=fmtp:' + pt + ' ' + out;
    });
  }
  return parts.join('\r\n');
}

// The Go bridge receives one SDP and has no trickle channel, so send the answer with candidates.
function waitIceGathering(pc, timeoutMs) {
  if (pc.iceGatheringState === 'complete') return Promise.resolve();
  return new Promise((resolve) => {
    const done = () => { pc.removeEventListener('icegatheringstatechange', check); resolve(); };
    const check = () => pc.iceGatheringState === 'complete' && done();
    pc.addEventListener('icegatheringstatechange', check);
    setTimeout(done, timeoutMs);
  });
}

export const callService = new CallService();
