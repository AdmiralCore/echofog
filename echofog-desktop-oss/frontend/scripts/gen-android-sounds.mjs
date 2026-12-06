// Renders the sounds of the phone's notifications into WAV files (echofog-android-oss/app/src/main/res/raw/), from the
// same synthesizer as the sounds of the window. Run from the frontend folder:
//   node scripts/gen-android-sounds.mjs            (writes res/raw)
//   node scripts/gen-android-sounds.mjs --all DIR  (every sound of the app, for listening)
import { mkdirSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { SOUNDS, synth, encodeWav } from '../src/lib/soundDefs.js';

const RATE = 44100;

/** The file name (a resource name: lower case, no dots) -> the sound it carries and the length it is padded to, seconds. */
export const ANDROID_SOUNDS = {
  ef_message: { sound: 'receive', seconds: 0 },
  ef_mention: { sound: 'mention', seconds: 0 },
  // the ringtone of a call repeats until answered: the tune, then a pause of its own
  ef_ring: { sound: 'ring', seconds: 2.8 },
};

function padded(samples, seconds) {
  const n = Math.round(seconds * RATE);
  if (n <= samples.length) return samples;
  const out = new Float32Array(n);
  out.set(samples);
  return out;
}

/** name -> the bytes of the WAV file. */
export function buildAll() {
  const out = {};
  for (const [name, d] of Object.entries(ANDROID_SOUNDS)) out[name] = encodeWav(padded(synth(d.sound, RATE), d.seconds), RATE);
  return out;
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  const all = process.argv.indexOf('--all');
  if (all > 0) {
    const dir = process.argv[all + 1];
    mkdirSync(dir, { recursive: true });
    for (const name of Object.keys(SOUNDS)) writeFileSync(`${dir}/${name}.wav`, encodeWav(synth(name, RATE), RATE));
    console.log('wrote', Object.keys(SOUNDS).length, 'sounds to', dir);
  } else {
    const dir = new URL('../../../echofog-android-oss/app/src/main/res/raw/', import.meta.url);
    mkdirSync(dir, { recursive: true });
    for (const [name, bytes] of Object.entries(buildAll())) writeFileSync(new URL(name + '.wav', dir), bytes);
    console.log('wrote', Object.keys(ANDROID_SOUNDS).length, 'files to res/raw');
  }
}
