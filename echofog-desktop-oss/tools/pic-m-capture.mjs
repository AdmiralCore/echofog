#!/usr/bin/env node
// pic-m-capture (PIC-M-2): reference clips with real content, made from the app's own interface. A headless Chrome opens
// the mock preview of the frontend (vite dev, ?mock), the tool draws the clip frame by frame (virtual time, so every
// frame is exact at the asked rate) and ffmpeg keeps it lossless (ffv1, yuv420p). Nothing of the screen is recorded.
//
// The page is a development build of the frontend, so no server is needed:
//
//   cd frontend && NODE_ENV=development npx vite build --mode development --base ./ --outDir D:/echofog-clips/real/ui --emptyOutDir
//   node tools/pic-m-capture.mjs --url file:///D:/echofog-clips/real/ui/index.html --kind game3d|chat|video --size 1920x1080 --fps 60 --out D:/echofog-clips/real/game3d-1080p60.mkv
//
//   game3d  the 3D backgrounds of the themes (lib/shaders.js), fast time: stars flying, the ocean, the galaxy, 3 s each
//   chat    a long chat with small text, emoji and pictures, scrolled at a steady speed
//   video   the chat standing still over a moving 3D background (30 moves a second), like a video wallpaper
import { spawn } from 'node:child_process';
import { mkdtempSync, rmSync, mkdirSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, dirname } from 'node:path';
import { pathToFileURL, fileURLToPath } from 'node:url';
import { readFileSync } from 'node:fs';
import { parseCaptureArgs, frameCount } from './pic-m-capture-lib.mjs';

const CHROME = process.env.CHROME || 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function chrome(profile, width, height) {
  const p = spawn(CHROME, ['--headless=new', '--remote-debugging-port=0', '--user-data-dir=' + profile, '--no-first-run', '--no-default-browser-check',
    '--hide-scrollbars', '--allow-file-access-from-files', '--force-device-scale-factor=1', `--window-size=${width},${height}`, '--use-angle=d3d11', '--ignore-gpu-blocklist', '--mute-audio', 'about:blank'],
  { stdio: ['ignore', 'ignore', 'pipe'] });
  const port = await new Promise((res, rej) => {
    let err = '';
    p.stderr.on('data', (d) => { err += d; const m = /DevTools listening on ws:\/\/127\.0\.0\.1:(\d+)/.exec(err); if (m) res(+m[1]); });
    p.on('exit', () => rej(new Error('chrome ended: ' + err.slice(-500))));
    setTimeout(() => rej(new Error('chrome did not start')), 30000);
  });
  const tabs = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  const ws = new WebSocket(tabs.find((t) => t.type === 'page').webSocketDebuggerUrl);
  await new Promise((r, j) => { ws.onopen = r; ws.onerror = j; });
  let id = 0;
  const waiting = new Map();
  ws.onmessage = (e) => { const m = JSON.parse(e.data); const w = waiting.get(m.id); if (w) { waiting.delete(m.id); m.error ? w[1](new Error(m.error.message)) : w[0](m.result); } };
  const send = (method, params = {}) => new Promise((r, j) => { waiting.set(++id, [r, j]); ws.send(JSON.stringify({ id, method, params })); });
  const run = async (expression) => {
    const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
    return r.result.value;
  };
  return { send, run, close: () => { ws.close(); p.kill(); } };
}

// the app's shaders as plain statements, to be run in the page
const shaderSource = () => readFileSync(join(dirname(fileURLToPath(import.meta.url)), '..', 'frontend', 'src', 'lib', 'shaders.js'), 'utf8').replace(/^export /gm, '');

// the page side: a canvas of the clip's size over everything, drawn by the app's own shaders
const scenesJs = (w, h) => `(async () => {
  const m = await (async () => { ${shaderSource()}; return { SH, glMake }; })();
  const cv = document.createElement('canvas'); cv.width = ${w}; cv.height = ${h};
  cv.style.cssText = 'position:fixed;left:0;top:0;width:100vw;height:100vh;z-index:99999';
  window.__draw = {};
  const parts = ['warp', 'sea', 'galaxy'].map((id) => { const c = document.createElement('canvas'); c.width = ${w}; c.height = ${h}; const g = m.glMake(c, id); if (!g) throw new Error('no WebGL for ' + id); return { id, c, g, t0: m.SH[id].t0 }; });
  window.__frame = (t, total) => {
    const n = Math.min(parts.length - 1, Math.floor(t / (total / parts.length)));
    const p = parts[n]; p.g.draw(p.t0 + t * 3, [143, 123, 255]);
    return p.c.toDataURL('image/png');
  };
  return true;
})()`;

const chatJs = `(async () => {
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const click = (re) => { const el = [...document.querySelectorAll('button, [role=button], li, a')].filter((e) => re.test(e.innerText || '') && e.offsetParent && e.getBoundingClientRect().height < 110).sort((x, y) => x.innerText.length - y.innerText.length)[0]; if (el) el.click(); return !!el; };
  for (let i = 0; i < 100 && !click(/Alice Moreau/); i++) await sleep(200);
  await sleep(1500);
  const box = [...document.querySelectorAll('*')].filter((e) => e.scrollHeight > e.clientHeight + 50 && /auto|scroll/.test(getComputedStyle(e).overflowY) && e.clientWidth > 400).sort((a, b) => b.clientWidth - a.clientWidth)[0];
  if (!box) throw new Error('no chat scroll area');
  const list = box.children.length > 3 ? box : [...box.querySelectorAll('*')].sort((a, b) => b.children.length - a.children.length)[0];
  const first = [...list.children];
  const emoji = ['🚀', '🔥', '😄', '👍', '🎮', '🌌', '📎', '✅'];
  for (let k = 0; list.scrollHeight < 30000 && k < 60; k++) for (const c of first) { const n = c.cloneNode(true); const w = document.createTreeWalker(n, NodeFilter.SHOW_TEXT); let t; while ((t = w.nextNode())) if (t.nodeValue.trim().length > 12) { t.nodeValue += ' ' + emoji[(k + t.nodeValue.length) % emoji.length]; break; } list.appendChild(n); }
  window.__box = box;
  return { height: box.scrollHeight, items: list.children.length };
})()`;

export async function capture(a) {
  const profile = mkdtempSync(join(tmpdir(), 'pic-m-chrome-'));
  const c = await chrome(profile, a.width, a.height);
  mkdirSync(dirname(a.out), { recursive: true });
  const ff = spawn('ffmpeg', ['-v', 'error', '-y', '-f', 'image2pipe', '-framerate', String(a.fps), '-c:v', 'png', '-i', '-', '-an', '-pix_fmt', 'yuv420p', '-c:v', 'ffv1', '-level', '3', '-g', '1', '-slices', '16', a.out], { stdio: ['pipe', 'inherit', 'inherit'] });
  const done = new Promise((r, j) => ff.on('exit', (code) => (code === 0 ? r() : j(new Error('ffmpeg ' + code)))));
  const put = (buf) => new Promise((r) => (ff.stdin.write(buf) ? r() : ff.stdin.once('drain', r)));
  try {
    // a chat is laid out as a 1920-wide window and scaled up, as a screen with 133 % does
    const scale = a.kind === 'game3d' ? 1 : a.width / 1920;
    await c.send('Emulation.setDeviceMetricsOverride', { width: Math.round(a.width / scale), height: Math.round(a.height / scale), deviceScaleFactor: scale, mobile: false });
    await c.send('Page.enable');
    await c.send('Page.navigate', { url: a.url + '?mock&theme=dark&lang=en&remembered' });
    await sleep(5000);
    const n = frameCount(a);
    if (a.kind !== 'chat') await c.run(scenesJs(a.kind === 'game3d' ? a.width : 960, a.kind === 'game3d' ? a.height : 540));
    if (a.kind !== 'game3d') console.log('chat', JSON.stringify(await c.run(chatJs)));
    if (a.kind === 'video') {
      // the moving scene lies behind the window and shows through it
      await c.run(`(() => { const img = document.createElement('img'); img.id = '__bg'; img.style.cssText = 'position:fixed;left:0;top:0;width:100vw;height:100vh;z-index:99998;pointer-events:none;opacity:.38;mix-blend-mode:screen'; document.body.appendChild(img); return true; })()`);
    }
    for (let i = 0; i < n; i++) {
      const t = i / a.fps;
      let png;
      if (a.kind === 'game3d') {
        png = (await c.run(`window.__frame(${t}, ${a.seconds})`)).split(',')[1];
      } else {
        if (a.kind === 'chat') await c.run(`(() => { const b = window.__box; b.scrollTop = Math.round(${t} * 900); return new Promise((r) => requestAnimationFrame(() => r(true))); })()`);
        else await c.run(`(async () => { const img = document.getElementById('__bg'); img.src = window.__frame(${Math.floor(t * 30) / 30}, ${a.seconds}); await img.decode(); window.__box.scrollTop = 4000; await new Promise((r) => requestAnimationFrame(() => r())); return true; })()`);
        png = (await c.send('Page.captureScreenshot', { format: 'png', optimizeForSpeed: true })).data;
      }
      await put(Buffer.from(png, 'base64'));
      if (i % 200 === 0) console.log(a.kind, 'frame', i, 'of', n);
    }
    ff.stdin.end();
    await done;
  } finally {
    c.close();
    await sleep(1500);
    try { rmSync(profile, { recursive: true, force: true }); } catch { /* chrome may still hold a file */ }
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  capture(parseCaptureArgs(process.argv.slice(2))).then(() => process.exit(0), (e) => { console.error(e.message); process.exit(1); });
}
