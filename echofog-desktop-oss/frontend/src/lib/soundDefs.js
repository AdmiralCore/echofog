// The interface sounds as data and a pure synthesizer (no WebAudio): the same notes feed the player of the window and the
// generator of the WAV files of the Android host. Soft sine tones with gentle attacks and long, quiet tails, a little bell
// overtone and a warm low-pass. All of it is made here: no samples, no files from elsewhere.

// note frequencies
export const N = {
  A3: 220, C4: 261.63, E4: 329.63, G4: 392, A4: 440, B4: 493.88, Cs5: 554.37, C5: 523.25, D5: 587.33,
  E5: 659.25, G5: 783.99, A5: 880, B5: 987.77, D6: 1174.66,
};

/**
 * Each sound is a list of notes: { f, at, dur, gain, to (glide target), type, bell (overtone) }.
 * Levels are low on purpose; the master volume comes on top.
 */
export const SOUNDS = {
  click: { len: 0.06, notes: [{ f: 1250, to: 950, at: 0, dur: 0.045, gain: 0.07, attack: 0.002 }] },
  tab: { len: 0.08, notes: [{ f: 760, to: 560, at: 0, dur: 0.06, gain: 0.08, attack: 0.002 }] },
  toggleOn: { len: 0.12, notes: [{ f: 740, to: 1000, at: 0, dur: 0.09, gain: 0.09, attack: 0.003, glide: 0.06 }] },
  toggleOff: { len: 0.12, notes: [{ f: 1000, to: 700, at: 0, dur: 0.09, gain: 0.08, attack: 0.003, glide: 0.06 }] },
  open: { len: 0.16, notes: [{ f: 560, to: 880, at: 0, dur: 0.12, gain: 0.09, attack: 0.004, glide: 0.08 }] },
  close: { len: 0.16, notes: [{ f: 880, to: 520, at: 0, dur: 0.12, gain: 0.08, attack: 0.004, glide: 0.08 }] },
  send: { len: 0.25, notes: [{ f: N.D5, to: N.A5, at: 0, dur: 0.18, gain: 0.22, glide: 0.07 }] },
  receiveOpen: { len: 0.4, notes: [{ f: N.B5, at: 0, dur: 0.22, gain: 0.12, bell: true }] },
  receive: {
    len: 0.9,
    notes: [
      { f: N.E5, at: 0, dur: 0.55, gain: 0.2, bell: true },
      { f: N.B5, at: 0.11, dur: 0.7, gain: 0.17, bell: true },
    ],
  },
  mention: {
    len: 1.1,
    notes: [
      { f: N.E5, at: 0, dur: 0.4, gain: 0.18, bell: true },
      { f: N.G5, at: 0.1, dur: 0.4, gain: 0.18, bell: true },
      { f: N.B5, at: 0.2, dur: 0.4, gain: 0.18, bell: true },
      { f: N.D6, at: 0.3, dur: 0.7, gain: 0.16, bell: true },
    ],
  },
  reaction: { len: 0.35, notes: [{ f: N.G5, at: 0, dur: 0.16, gain: 0.1, bell: true }, { f: N.D6, at: 0.07, dur: 0.2, gain: 0.08, bell: true }] },
  fileIn: {
    len: 0.7,
    notes: [
      { f: N.C5, at: 0, dur: 0.3, gain: 0.16, bell: true },
      { f: N.G5, at: 0.12, dur: 0.5, gain: 0.15, bell: true },
    ],
  },
  fileOut: { len: 0.3, notes: [{ f: N.A4, to: N.E5, at: 0, dur: 0.2, gain: 0.16, glide: 0.1 }] },
  recStart: {
    len: 0.4,
    notes: [
      { f: N.E5, at: 0, dur: 0.14, gain: 0.14 },
      { f: N.A5, at: 0.1, dur: 0.2, gain: 0.14 },
    ],
  },
  recStop: {
    len: 0.4,
    notes: [
      { f: N.A5, at: 0, dur: 0.14, gain: 0.14 },
      { f: N.E5, at: 0.1, dur: 0.2, gain: 0.14 },
    ],
  },
  recCancel: { len: 0.3, notes: [{ f: N.E4, to: N.A3, at: 0, dur: 0.2, gain: 0.14, type: 'triangle', glide: 0.15 }] },
  join: {
    len: 0.85,
    notes: [
      { f: N.C5, at: 0, dur: 0.4, gain: 0.17, bell: true },
      { f: N.E5, at: 0.09, dur: 0.4, gain: 0.17, bell: true },
      { f: N.G5, at: 0.18, dur: 0.6, gain: 0.17, bell: true },
    ],
  },
  leave: {
    len: 0.85,
    notes: [
      { f: N.G4, at: 0, dur: 0.4, gain: 0.15, bell: true },
      { f: N.E4, at: 0.1, dur: 0.4, gain: 0.15, bell: true },
      { f: N.C4, at: 0.2, dur: 0.6, gain: 0.16, bell: true },
    ],
  },
  peerJoin: { len: 0.55, notes: [{ f: N.E5, at: 0, dur: 0.3, gain: 0.1, bell: true }, { f: N.A5, at: 0.08, dur: 0.3, gain: 0.08, bell: true }] },
  peerLeave: { len: 0.55, notes: [{ f: N.A5, at: 0, dur: 0.3, gain: 0.08, bell: true }, { f: N.E5, at: 0.08, dur: 0.3, gain: 0.1, bell: true }] },
  error: {
    len: 0.45,
    notes: [
      { f: N.E4, to: N.C4, at: 0, dur: 0.16, gain: 0.2, type: 'triangle', glide: 0.12 },
      { f: N.C4, to: N.A3, at: 0.15, dur: 0.22, gain: 0.18, type: 'triangle', glide: 0.15 },
    ],
  },
  busy: {
    len: 1.0,
    notes: [
      { f: N.A4, at: 0, dur: 0.18, gain: 0.14, type: 'triangle' },
      { f: N.A4, at: 0.3, dur: 0.18, gain: 0.14, type: 'triangle' },
      { f: N.A4, at: 0.6, dur: 0.18, gain: 0.14, type: 'triangle' },
    ],
  },
  reconnect: { len: 0.6, notes: [{ f: N.E5, at: 0, dur: 0.12, gain: 0.1 }, { f: N.E5, at: 0.22, dur: 0.12, gain: 0.1 }] },
  muteOn: { len: 0.2, notes: [{ f: N.A5, to: N.E5, at: 0, dur: 0.14, gain: 0.14, glide: 0.06 }] },
  muteOff: { len: 0.2, notes: [{ f: N.E5, to: N.A5, at: 0, dur: 0.14, gain: 0.14, glide: 0.06 }] },
  screenOn: {
    len: 0.5,
    notes: [
      { f: N.E5, to: N.B5, at: 0, dur: 0.16, gain: 0.14, glide: 0.1 },
      { f: N.B5, at: 0.12, dur: 0.3, gain: 0.12, bell: true },
    ],
  },
  screenOff: {
    len: 0.5,
    notes: [
      { f: N.B5, to: N.E5, at: 0, dur: 0.16, gain: 0.14, glide: 0.1 },
      { f: N.E5, at: 0.12, dur: 0.3, gain: 0.12, bell: true },
    ],
  },
  invite: {
    len: 1.0,
    notes: [
      { f: N.G4, at: 0, dur: 0.35, gain: 0.15, bell: true },
      { f: N.C5, at: 0.1, dur: 0.35, gain: 0.15, bell: true },
      { f: N.E5, at: 0.2, dur: 0.35, gain: 0.15, bell: true },
      { f: N.G5, at: 0.3, dur: 0.6, gain: 0.15, bell: true },
    ],
  },
  ring: {
    len: 1.6,
    notes: [
      { f: N.A4, at: 0, dur: 0.5, gain: 0.18, bell: true },
      { f: N.Cs5, at: 0.16, dur: 0.5, gain: 0.18, bell: true },
      { f: N.E5, at: 0.32, dur: 0.5, gain: 0.18, bell: true },
      { f: N.A5, at: 0.48, dur: 1.0, gain: 0.15, bell: true },
    ],
  },
  // the tone the caller hears while the other side rings: two soft pulses
  ringback: {
    len: 1.8,
    notes: [
      { f: N.A4, at: 0, dur: 0.7, gain: 0.11, attack: 0.05 },
      { f: N.Cs5, at: 0, dur: 0.7, gain: 0.09, attack: 0.05 },
      { f: N.A4, at: 0.9, dur: 0.7, gain: 0.11, attack: 0.05 },
      { f: N.Cs5, at: 0.9, dur: 0.7, gain: 0.09, attack: 0.05 },
    ],
  },
};

const PARTIALS_BELL = [[1, 1], [2, 0.18], [3, 0.05]];
const FLOOR = 0.0001;

/** The cutoff and resonance of the warm low-pass the notes go through. */
const LOWPASS_HZ = 3800;
const LOWPASS_Q = 0.5;

function addNote(out, rate, n) {
  const attack = n.attack ?? 0.012;
  const start = Math.round(n.at * rate);
  const end = n.at + n.dur;
  for (const [mult, level] of n.bell ? PARTIALS_BELL : [[1, 1]]) {
    const peak = n.gain * level;
    const decayEnd = mult === 1 ? end : n.at + n.dur / (mult * 1.5);
    const glide = n.glide || n.dur * 0.6;
    let phase = 0;
    const last = Math.min(out.length, Math.ceil((end + 0.05) * rate));
    for (let i = start; i < last; i++) {
      const t = i / rate;
      const dt = t - n.at;
      // the frequency: a glide is exponential, then it holds
      let f = n.f * mult;
      if (n.to) f = n.f * mult * Math.pow(n.to / n.f, Math.min(1, dt / glide));
      phase += f / rate;
      phase -= Math.floor(phase);
      // the gain: a linear attack, then an exponential decay to the floor
      let g;
      if (t >= end) g = 0;
      else if (dt < attack) g = FLOOR + (peak - FLOOR) * (dt / attack);
      else if (t >= decayEnd) g = FLOOR;
      else g = peak * Math.pow(FLOOR / peak, (t - (n.at + attack)) / Math.max(1e-6, decayEnd - (n.at + attack)));
      const wave = n.type === 'triangle' ? 1 - 4 * Math.abs(phase - 0.5) : Math.sin(2 * Math.PI * phase);
      out[i] += wave * g;
    }
  }
}

function lowpass(x, rate) {
  const w0 = (2 * Math.PI * LOWPASS_HZ) / rate;
  const alpha = Math.sin(w0) / (2 * LOWPASS_Q);
  const cos = Math.cos(w0);
  const a0 = 1 + alpha;
  const b0 = (1 - cos) / 2 / a0;
  const b1 = (1 - cos) / a0;
  const b2 = b0;
  const a1 = (-2 * cos) / a0;
  const a2 = (1 - alpha) / a0;
  let x1 = 0, x2 = 0, y1 = 0, y2 = 0;
  const y = new Float32Array(x.length);
  for (let i = 0; i < x.length; i++) {
    const v = b0 * x[i] + b1 * x1 + b2 * x2 - a1 * y1 - a2 * y2;
    x2 = x1; x1 = x[i]; y2 = y1; y1 = v;
    y[i] = v;
  }
  return y;
}

/** The samples (mono, -1..1) of a named sound at a rate: the same ones on every run. */
export function synth(name, rate = 44100) {
  const def = SOUNDS[name];
  if (!def) return new Float32Array(0);
  const raw = new Float64Array(Math.ceil(rate * (def.len + 0.1)));
  for (const n of def.notes) addNote(raw, rate, n);
  return lowpass(raw, rate);
}

/** A 16-bit mono PCM WAV file of the samples. */
export function encodeWav(samples, rate = 44100) {
  const bytes = new Uint8Array(44 + samples.length * 2);
  const v = new DataView(bytes.buffer);
  const text = (at, s) => { for (let i = 0; i < s.length; i++) bytes[at + i] = s.charCodeAt(i); };
  text(0, 'RIFF');
  v.setUint32(4, 36 + samples.length * 2, true);
  text(8, 'WAVE');
  text(12, 'fmt ');
  v.setUint32(16, 16, true);
  v.setUint16(20, 1, true);
  v.setUint16(22, 1, true);
  v.setUint32(24, rate, true);
  v.setUint32(28, rate * 2, true);
  v.setUint16(32, 2, true);
  v.setUint16(34, 16, true);
  text(36, 'data');
  v.setUint32(40, samples.length * 2, true);
  for (let i = 0; i < samples.length; i++) {
    v.setInt16(44 + i * 2, Math.round(Math.max(-1, Math.min(1, samples[i])) * 32767), true);
  }
  return bytes;
}
