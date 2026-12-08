// A part of the call service (call.service.js).
import { get } from 'svelte/store';
import { tr } from '../i18n/index.js';
import { log, errAttrs } from '../uilog.js';
import { streamErrorMessage, callErrorMessage } from '../call-errors.js';
import { nativeLimit } from './streamrates.js';
import { observeVideo, probeScreenHz, screenHz } from '../framepace.js';
import { callState, app, short } from './call-state.js';
import { VIDEO_SLOTS } from './call-sdp.js';

// The CallWatch part of CallService: its methods are copied onto the service (call.service.js).
export class CallWatch {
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
}
