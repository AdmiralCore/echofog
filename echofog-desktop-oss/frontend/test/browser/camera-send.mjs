// PHONE-VIDEO-SEND-1: the camera turned on in a voice call must leave the window as RTP.
// Runs in a real Chromium with a fake camera (not part of `npm test`):
//   node test/browser/camera-send.mjs [path-to-chrome]
// It builds the same layout as the Go bridge (audio line, camera line recvonly, H264 only), answers as the call
// window does (camera line sendonly, H264 preferred), turns the camera on with openCamera/putCameraTrack and reads
// outbound-rtp of the video sender: packetsSent must be > 0.
import http from 'node:http';
import { readFileSync } from 'node:fs';
import { spawn } from 'node:child_process';

const chrome = process.argv[2] || 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const lib = (p) => readFileSync(new URL('../../src/lib/' + p, import.meta.url));

const page = `<!doctype html><meta charset=utf-8><body><pre id=out>running</pre><script type=module>
import { openCamera, putCameraTrack, videoSent, cameraConstraints } from '/lib/phonecamera.js';
const out = (o) => { document.getElementById('out').textContent = 'RESULT'; fetch('/result', { method: 'POST', body: JSON.stringify(o) }); };
try {
  const bridge = new RTCPeerConnection();
  const win = new RTCPeerConnection();
  bridge.onicecandidate = (e) => e.candidate && win.addIceCandidate(e.candidate);
  win.onicecandidate = (e) => e.candidate && bridge.addIceCandidate(e.candidate);
  const h264 = (kind) => RTCRtpSender.getCapabilities(kind).codecs.filter((c) => c.mimeType === 'video/H264');
  bridge.addTransceiver('audio', { direction: 'recvonly' });
  const bv = bridge.addTransceiver('video', { direction: 'recvonly' });
  if (h264('video').length) bv.setCodecPreferences(h264('video'));
  const mode = new URLSearchParams(location.search).get('mode');
  await bridge.setLocalDescription(await bridge.createOffer());
  await win.setRemoteDescription(bridge.localDescription);
  const [aTx, vTx] = win.getTransceivers();
  if (mode !== 'recvonly') { aTx.direction = 'sendonly'; vTx.direction = 'sendonly'; }
  if (h264('video').length) vTx.setCodecPreferences(h264('video'));
  await win.setLocalDescription(await win.createAnswer());
  await bridge.setRemoteDescription(win.localDescription);
  await new Promise((r) => { const t = setInterval(() => win.connectionState === 'connected' && (clearInterval(t), r()), 100); });
  const q = { width: 640, height: 360, fps: 30 };
  const cam = await openCamera((c) => navigator.mediaDevices.getUserMedia(c), cameraConstraints({ phone: false, facing: 'user', quality: q }));
  const put = await putCameraTrack(vTx, cam.getVideoTracks()[0]);
  await new Promise((r) => setTimeout(r, 2500));
  const sent = await videoSent(win, vTx.sender);
  out({ mode, put, sent, h264: h264('video').length });
} catch (e) { out({ error: String(e && e.message || e) }); }
</script>`;

let onResult = null;
const server = http.createServer((req, res) => {
  const u = new URL(req.url, 'http://x');
  if (u.pathname === '/result') { let b = ''; req.on('data', (d) => { b += d; }); req.on('end', () => { res.end(); onResult?.(JSON.parse(b)); }); return; }
  if (u.pathname === '/') { res.setHeader('content-type', 'text/html'); return res.end(page); }
  if (u.pathname.startsWith('/lib/')) { res.setHeader('content-type', 'text/javascript'); return res.end(lib(u.pathname.slice(5))); }
  res.statusCode = 404; res.end();
});
await new Promise((r) => server.listen(0, '127.0.0.1', r));
const port = server.address().port;

async function run(mode) {
  const args = ['--headless=new', '--disable-gpu', '--no-sandbox', '--use-fake-device-for-media-stream', '--use-fake-ui-for-media-stream',
    `--user-data-dir=${process.env.TEMP || '.'}/cam-send-${mode}-${Date.now()}`, `http://127.0.0.1:${port}/?mode=${mode}`];
  const p = spawn(chrome, args, { stdio: 'ignore' });
  const res = await new Promise((r) => { onResult = r; setTimeout(() => r({ error: 'timeout' }), 45000); });
  p.kill();
  return res;
}

const good = await run('sendonly');
const bad = await run('recvonly');
server.close();
console.log('window answers sendonly :', JSON.stringify(good));
console.log('line left recvonly      :', JSON.stringify(bad));
const ok = !good.error && good.sent.packets > 0 && good.put.sends && !bad.error && bad.sent.packets === 0 && !bad.put.sends;
console.log(ok ? 'OK' : 'FAIL');
process.exit(ok ? 0 : 1);
