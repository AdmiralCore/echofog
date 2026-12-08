// A part of the call service (call.service.js).
import { get } from 'svelte/store';
import { tr } from '../i18n/index.js';
import { log, errAttrs } from '../uilog.js';
import { createLinkKeeper } from '../medialink.js';
import { createNoFrameEscalation, createShowWatch, shownFrames, readInbound } from '../bridgewatch.js';
import { app, callState } from './call-state.js';
import { bridgeOffer, LOCAL_LINES, AUDIO_SLOTS, VIDEO_SLOTS, STREAM_AUDIO_SLOTS, bridgeAnswer, waitIceGathering, LOCAL, applySenderQuality, WHISPER_TX } from './call-sdp.js';

/** The call ended while a rebuild of the bridge was under way (FREEZE-3c G4). */
export class CallEnded extends Error {}

// The CallBridge part of CallService: its methods are copied onto the service (call.service.js).
export class CallBridge {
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
}
