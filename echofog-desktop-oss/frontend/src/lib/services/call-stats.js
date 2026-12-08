// A part of the call service (call.service.js).
import { log } from '../uilog.js';
import { rateKbps } from './call-sdp.js';

// how often the WebRTC numbers go into the log while in a call
export const STATS_EVERY_MS = 60_000;

// The CallStats part of CallService: its methods are copied onto the service (call.service.js).
export class CallStats {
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
}
