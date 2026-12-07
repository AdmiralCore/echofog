import { writable } from 'svelte/store';

// CALL-VOICE-CBR: an Opus packet of a variable bitrate is as long as what was said in it, so its size alone tells
// speech from a pause to whoever sees the encrypted traffic. The encoder is therefore asked for a constant bitrate and
// no DTX (which would show a pause as a gap). The browser follows the parameters of the offer it is given.

const KEY = 'echofog.voiceSaveTraffic';
const CONSTANT = [['cbr', '1'], ['usedtx', '0'], ['maxaveragebitrate', '24000']];

function read() {
  try { return localStorage.getItem(KEY) === '1'; } catch (_) { return false; }
}

/** "Save traffic": a variable bitrate for the voice. Off by default. */
export const voiceSaveTraffic = writable(read());
voiceSaveTraffic.subscribe((v) => {
  try { localStorage.setItem(KEY, v ? '1' : '0'); } catch (_) { /* private mode */ }
});

/** The offer with a constant bitrate asked of every Opus type on the given m-lines (0-based), unless saveTraffic. */
export function opusVoice(sdp, lines, saveTraffic) {
  if (saveTraffic) return sdp;
  const parts = sdp.split(/\r\n(?=m=)/);
  const want = new Set(lines.map((i) => i + 1)); // parts[0] is the session part
  for (let i = 1; i < parts.length; i++) {
    if (!want.has(i)) continue;
    for (const [, pt] of [...parts[i].matchAll(/a=rtpmap:(\d+) opus\/48000[^\r\n]*/gi)]) {
      const line = new RegExp('a=fmtp:' + pt + ' ([^\r\n]*)');
      const kept = (line.exec(parts[i])?.[1] ?? '').split(';')
        .filter((p) => p && !CONSTANT.some(([k]) => p.trim().startsWith(k + '=')));
      const fmtp = 'a=fmtp:' + pt + ' ' + [...kept, ...CONSTANT.map(([k, v]) => k + '=' + v)].join(';');
      parts[i] = line.test(parts[i])
        ? parts[i].replace(line, fmtp)
        : parts[i].replace(new RegExp('a=rtpmap:' + pt + ' [^\r\n]*'), (map) => map + '\r\n' + fmtp);
    }
  }
  return parts.join('\r\n');
}
