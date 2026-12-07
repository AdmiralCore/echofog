// CALL-VOICE-CBR: does the browser's Opus encoder follow what opusVoice asks of it?
// Runs in a real Chromium or Edge (the engine of WebView2), not part of `npm test`:
//   node test/browser/voice-cbr.mjs [path-to-browser]
// The offer of a stand-in bridge is rewritten as the call window does it, 10 s of silence and then 10 s of a
// speech-like sound go out on the microphone line, and the size of every encoded frame is taken. With the constant
// bitrate the sizes may differ by 1 byte at most; the run that saves traffic shows that the measure would see it.
import http from 'node:http';
import { readFileSync } from 'node:fs';
import { spawn } from 'node:child_process';

const browser = process.argv[2] || 'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe';
const lib = (p) => readFileSync(new URL('../../src/lib/' + p, import.meta.url));
const stores = 'export const writable = (v) => ({ subscribe: (f) => (f(v), () => {}), set: (x) => { v = x; } });';

const page = `<!doctype html><meta charset=utf-8><body><pre>running</pre>
<script type=importmap>{"imports":{"svelte/store":"/store.js"}}</script>
<script type=module>
import { opusVoice } from '/lib/voicecbr.js';
const out = (o) => fetch('/result', { method: 'POST', body: JSON.stringify(o) });
const wait = (ms) => new Promise((r) => setTimeout(r, ms));
try {
  const save = new URLSearchParams(location.search).get('save') === '1';
  const ac = new AudioContext();
  await ac.resume();
  const dest = ac.createMediaStreamDestination();
  const level = ac.createGain();
  level.gain.value = 0;
  level.connect(dest);
  // speech-like: a buzzing voice and noise, in syllables, with the pitch moving
  const voice = ac.createOscillator();
  voice.type = 'sawtooth';
  const noise = ac.createBufferSource();
  const buf = ac.createBuffer(1, ac.sampleRate, ac.sampleRate);
  buf.getChannelData(0).forEach((_, i, d) => { d[i] = (Math.random() - 0.5) * 0.6; });
  noise.buffer = buf; noise.loop = true;
  const syllable = ac.createGain();
  voice.connect(syllable); noise.connect(syllable); syllable.connect(level);
  voice.start(); noise.start();
  const talk = setInterval(() => {
    voice.frequency.value = 90 + Math.random() * 200;
    syllable.gain.value = Math.random() < 0.3 ? 0.02 : 0.2 + Math.random() * 0.6;
  }, 120);

  const bridge = new RTCPeerConnection();
  const win = new RTCPeerConnection({ encodedInsertableStreams: true });
  bridge.onicecandidate = (e) => e.candidate && win.addIceCandidate(e.candidate);
  win.onicecandidate = (e) => e.candidate && bridge.addIceCandidate(e.candidate);
  bridge.addTransceiver('audio', { direction: 'recvonly' });
  await bridge.setLocalDescription(await bridge.createOffer());
  await win.setRemoteDescription({ type: 'offer', sdp: opusVoice(bridge.localDescription.sdp, [0], save) });
  const [tx] = win.getTransceivers();
  tx.direction = 'sendonly';
  await tx.sender.replaceTrack(dest.stream.getAudioTracks()[0]);
  const sizes = { silence: [], speech: [] };
  let phase = null;
  const { readable, writable } = tx.sender.createEncodedStreams();
  readable.pipeThrough(new TransformStream({ transform(frame, c) { if (phase) sizes[phase].push(frame.data.byteLength); c.enqueue(frame); } })).pipeTo(writable);
  await win.setLocalDescription(await win.createAnswer());
  await bridge.setRemoteDescription(win.localDescription);
  await wait(3000);
  phase = 'silence'; await wait(10000);
  phase = null; level.gain.value = 1; await wait(500);
  phase = 'speech'; await wait(10000);
  phase = null; clearInterval(talk);
  const of = (a) => ({ frames: a.length, min: Math.min(...a), max: Math.max(...a) });
  out({ silence: of(sizes.silence), speech: of(sizes.speech) });
} catch (e) { out({ error: String(e && e.message || e) }); }
</script>`;

let onResult = null;
const server = http.createServer((req, res) => {
  const u = new URL(req.url, 'http://x');
  if (u.pathname === '/result') { let b = ''; req.on('data', (d) => { b += d; }); req.on('end', () => { res.end(); onResult?.(JSON.parse(b)); }); return; }
  if (u.pathname === '/') { res.setHeader('content-type', 'text/html'); return res.end(page); }
  res.setHeader('content-type', 'text/javascript');
  if (u.pathname === '/store.js') return res.end(stores);
  if (u.pathname.startsWith('/lib/')) return res.end(lib(u.pathname.slice(5)));
  res.statusCode = 404; res.end();
});
await new Promise((r) => server.listen(0, '127.0.0.1', r));
const port = server.address().port;

async function run(save) {
  const args = ['--headless=new', '--disable-gpu', '--no-first-run', '--autoplay-policy=no-user-gesture-required', '--mute-audio',
    `--user-data-dir=${process.env.TEMP || '.'}/voice-cbr-${save}-${Date.now()}`, `http://127.0.0.1:${port}/?save=${save}`];
  const p = spawn(browser, args, { stdio: 'ignore' });
  const res = await new Promise((r) => { onResult = r; setTimeout(() => r({ error: 'timeout' }), 60000); });
  p.kill();
  return res;
}

const constant = await run(0);
const saving = await run(1);
server.close();
console.log('constant bitrate :', JSON.stringify(constant));
console.log('saving traffic   :', JSON.stringify(saving));
const spread = (r) => Math.max(r.silence.max, r.speech.max) - Math.min(r.silence.min, r.speech.min);
const ok = !constant.error && !saving.error && constant.silence.frames > 400 && constant.speech.frames > 400
  && spread(constant) <= 1 && spread(saving) > 1;
console.log(ok ? 'OK' : 'FAIL');
process.exit(ok ? 0 : 1);
