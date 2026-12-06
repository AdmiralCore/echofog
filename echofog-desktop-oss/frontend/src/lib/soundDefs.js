// The interface sounds as data and a pure synthesizer (no WebAudio): the same notes feed the player of the window and the
// generator of the WAV files of the Android host.
export const N = {};
export const SOUNDS = {};
export function synth(name, rate = 44100) { return new Float32Array(0); }
export function encodeWav(samples, rate = 44100) { return new Uint8Array(0); }
