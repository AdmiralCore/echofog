// The queue of the screen sound's player: PCM comes from Go in 20 ms pieces through the UI's event queue
// (which stalls now and then), and the audio thread takes it out 128 frames at a time. It has no imports
// and no state outside the class: the very same text runs in the AudioWorklet (pcmPlayerSource) and in the tests.
//
// What it keeps: about START_MS queued. The sound card that captures and the one this context plays on keep
// slightly different time, so a frame in 500 is skipped or held to stay near that, which nobody hears.
// Running dry fades the last sample out over 64 samples and starting again fades in (a hard stop and start
// were clicks). A queue far too long (a UI stall that ended, the pieces came in one burst) is cut to TRIM_TO_MS
// at once, with a short ramp from the last sample out to the new one, so there is no step in the wave.

export class PcmQueue {
  constructor(rate = 48000) {
    // interleaved stereo samples in `v` ms
    this.ms = (v) => (2 * rate * v) / 1000;
    this.START_MS = 40; // starts to play when this much is queued (was 80)
    this.HOLD_MS = 15; // below this a frame is held now and then
    this.SKIP_MS = 80; // above this a frame is skipped now and then
    this.TRIM_ABOVE_MS = 120; // above this the queue is cut at once
    this.TRIM_TO_MS = 60; // to this
    this.XFADE = 128; // frames of the ramp after a cut
    this.q = [];
    this.at = 0;
    this.queued = 0;
    this.playing = false;
    this.gain = 0;
    this.n = 0;
    this.l = 0;
    this.r = 0;
    this.fade = 0; // frames of the ramp that are left
    this.hl = 0;
    this.hr = 0;
    this.trims = 0;
  }

  /** How much is queued, ms. */
  get queuedMs() { return this.queued / this.ms(1); }

  push(d) {
    if (!d || !d.length) return;
    this.q.push(d);
    this.queued += d.length;
  }

  // Drops the oldest samples down to `keep` and starts the ramp from the last sample played.
  cut(keep) {
    let drop = this.queued - keep;
    drop -= drop % 2; // whole frames
    while (drop > 0 && this.q.length) {
      const d = this.q[0];
      const have = d.length - this.at;
      if (have <= drop) { drop -= have; this.queued -= have; this.q.shift(); this.at = 0; } else { this.at += drop; this.queued -= drop; drop = 0; }
    }
    this.fade = this.XFADE;
    this.hl = this.l * this.gain; this.hr = this.r * this.gain; // the last sample played, the start of the ramp
    this.trims++;
  }

  take() {
    const d = this.q[0];
    if (!d) return false;
    this.l = d[this.at]; this.r = d[this.at + 1];
    this.at += 2; this.queued -= 2;
    if (this.at >= d.length) { this.q.shift(); this.at = 0; }
    return true;
  }

  /** Fills one block of output (l and r are Float32Array; r may be the same array as l). */
  render(l, r) {
    if (!this.playing && this.queued < this.ms(this.START_MS)) {
      for (let i = 0; i < l.length; i++) { l[i] = 0; if (r !== l) r[i] = 0; }
      return;
    }
    this.playing = true;
    if (this.queued > this.ms(this.TRIM_ABOVE_MS)) this.cut(this.ms(this.TRIM_TO_MS));
    for (let i = 0; i < l.length; i++) {
      if (++this.n % 500 === 0) {
        if (this.queued > this.ms(this.SKIP_MS)) this.take();
        else if (this.queued < this.ms(this.HOLD_MS) && this.gain === 1) { l[i] = this.l; r[i] = this.r; continue; }
      }
      if (this.take()) {
        this.gain = Math.min(1, this.gain + 1 / 128);
      } else {
        this.gain = Math.max(0, this.gain - 1 / 64);
        if (this.gain === 0) this.playing = false;
      }
      let ol = this.l * this.gain, or = this.r * this.gain;
      if (this.fade > 0) {
        // from the sample that went out before the cut to the sound that follows it
        const a = 1 - this.fade / this.XFADE;
        ol = this.hl * (1 - a) + ol * a; or = this.hr * (1 - a) + or * a;
        this.fade--;
      }
      l[i] = ol; r[i] = or;
    }
  }
}

/** The text of the worklet module: the class above and the processor that wraps it. */
export function pcmPlayerSource() {
  return `
const Q = ${PcmQueue.toString()};
class EchofogPcm extends AudioWorkletProcessor {
  constructor() {
    super();
    this.pcm = new Q(sampleRate);
    this.port.onmessage = (e) => this.pcm.push(e.data);
  }
  process(_, outputs) {
    const l = outputs[0][0], r = outputs[0][1] || l;
    this.pcm.render(l, r);
    return true;
  }
}
registerProcessor('echofog-pcm', EchofogPcm);
`;
}
