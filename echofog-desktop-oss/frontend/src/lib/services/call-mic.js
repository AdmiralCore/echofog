// A part of the call service (call.service.js).
import { get } from 'svelte/store';
import { tr } from '../i18n/index.js';
import { log, errAttrs } from '../uilog.js';
import { callState, app, savePrefs } from './call-state.js';

// The CallMic part of CallService: its methods are copied onto the service (call.service.js).
export class CallMic {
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
}
