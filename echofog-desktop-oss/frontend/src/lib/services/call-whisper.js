// A part of the call service (call.service.js).
import { get } from 'svelte/store';
import { tr } from '../i18n/index.js';
import { log, errAttrs } from '../uilog.js';
import { app, callState } from './call-state.js';

export const WHISPER_MAX_MS = 60_000; // the core owns the limit; this one only keeps the screen honest
export const WHISPER_POLL_MS = 400;
// an incoming whisper plays a little louder and brighter than the room's voices: it is "closer"
export const WHISPER_GAIN = 1.35;
export const WHISPER_SHELF_DB = 3;

// The CallWhisper part of CallService: its methods are copied onto the service (call.service.js).
export class CallWhisper {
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
}
