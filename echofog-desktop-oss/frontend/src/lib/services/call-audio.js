// A part of the call service (call.service.js).
import { get } from 'svelte/store';
import { paceKind } from '../pace-loop.js';
import { setSink } from '../sounds.js';
import { tr } from '../i18n/index.js';
import { log, errAttrs } from '../uilog.js';
import { videoStreams, callState, savePrefs, app, speakLevels } from './call-state.js';
import { LOCAL_LINES, AUDIO_SLOTS, VIDEO_SLOTS, STREAM_AUDIO_SLOTS, PREVIEW_SLOTS, WHISPER_TX } from './call-sdp.js';

export const SPEAKING_LEVEL = 0.035;
// the loudness of a voice as the ring of a tile draws it: peer -> 0..1 (rms of 0.25 is full), only while they speak
export const LEVEL_FULL = 0.25;

/** A voice level in steps of 5 % (0.05..1) for the ring of a tile. */
export function levelStep(v) {
  return Math.max(0.05, Math.min(1, Math.round((v / LEVEL_FULL) * 20) / 20));
}

export function rms(analyser, data) {
  analyser.getFloatTimeDomainData(data);
  let sum = 0;
  for (let i = 0; i < data.length; i++) sum += data[i] * data[i];
  return Math.sqrt(sum / data.length);
}

// The CallAudio part of CallService: its methods are copied onto the service (call.service.js).
export class CallAudio {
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
}
