// Development-only stand-in for the Wails bridge, enabled with `?mock` in `vite dev`.
// It fakes the Go core well enough to click through chats and calls in a plain browser:
// the "Go side" of the call loopback is a real second RTCPeerConnection with the same
// transceiver layout as the Pion bridge, fed by synthetic voices and canvas video, so the
// UI's slot mapping, per-speaker audio and stream tiles are exercised for real.
import { callService } from '../services/call.service.js';
import { theme } from '../stores/theme.js';
import { personColor } from '../overlay.js';
import { locale } from '../i18n/index.js';

// ?theme=light|dark and ?lang=en|ru choose the look of a screenshot without touching the saved choice
{
  const q = new URLSearchParams(location.search);
  if (q.get('theme')) theme.set(q.get('theme'));
  if (q.get('lang')) locale.set(q.get('lang'));
}

// deterministic pseudo-random 32-byte IDs, so avatar colours look like real sha256 peer IDs
const hex = (seed) => {
  let x = seed * 2654435761 >>> 0;
  return Array.from({ length: 64 }, () => {
    x ^= x << 13; x >>>= 0; x ^= x >>> 17; x ^= x << 5; x >>>= 0;
    return (x & 15).toString(16);
  }).join('');
};
const SELF = hex(1);
const ALICE = hex(2);
const BOB = hex(3);
const CAROL = hex(4);
const DAVE = hex(5);
const NAMES = { [ALICE]: 'Alice Moreau', [BOB]: 'Bob Ivanov', [CAROL]: 'Carol Chen', [DAVE]: 'Dave Novak' };

// STAGE-UI-1: a stage in the mock room. `?stage` opens the room already in stage (Alice speaks, this person hosts, Carol raises a hand
// a moment after, Dave is "without the stage"); without it the room is open and this person may start one. `?listener` makes this
// person a listener: the screen then shows the hand button. The real node judges who is heard; the mock only shows the screen's side.
const stageMock = { mode: 'open', epoch: 0, speakers: [], hands: [], without: [] };
const stageRole = () => (new URLSearchParams(location.search).has('listener') ? 'listener' : 'host');
const stageDev = (a) => ({ account: a, devices: [a] });
const stageSnapshot = () => {
  const on = stageMock.mode === 'stage';
  const host = stageRole() === 'host';
  const hosts = host ? [SELF] : [ALICE];
  return {
    mode: stageMock.mode, epoch: stageMock.epoch, speakers: [...stageMock.speakers], hosts: hosts.map(stageDev),
    hands: host ? stageMock.hands.map(stageDev) : [], without: host && on ? stageMock.without.map(stageDev) : [],
    host, speaker: host || stageMock.speakers.includes(SELF), waiting: false, unsigned: false,
  };
};
if (new URLSearchParams(location.search).has('stage')) {
  Object.assign(stageMock, { mode: 'stage', epoch: 2, speakers: [ALICE], without: [DAVE] });
  setTimeout(() => {
    stageMock.hands = [CAROL];
    emit('group:event', { kind: 'callhand', groupId: stageGid, room: stageRoom, callId: stageCall, from: CAROL, up: true });
  }, 2500);
}
let stageGid = '';
let stageRoom = '';
let stageCall = '';
const stageTell = (gid, room, callId) => {
  [stageGid, stageRoom, stageCall] = [gid, room, callId];
  emit('group:event', { kind: 'callstage', groupId: gid, room, callId, phase: 'roster', mode: stageMock.mode, epoch: stageMock.epoch, speakers: [...stageMock.speakers] });
};

const now = Date.now();
const LOG_LINES = [
  ['info', 'Swarm: connected', { peer: 'ab12…9f', addr: '203.0.113.7:4001' }], ['debug', 'DHT: refresh bucket', { bucket: '12' }],
  ['info', 'NAT: classified', { type: 'port-restricted', mapped: 'true' }], ['warn', 'Relay: slow pulse', { ms: '410' }],
  ['debug', 'Call: link pulse', { relay: 'cd34…01' }], ['error', 'Exit probe failed', { domain: 'youtube.com', reason: 'timeout' }],
  ['info', 'Messenger: delivered', { to: 'Alice Moreau' }],
];
const logsStart = Date.now() - 90 * 1000;
function logsMock() {
  const n = Math.floor((Date.now() - logsStart) / 900);
  return Array.from({ length: Math.min(n, 2000) }, (_, i) => {
    const k = n - Math.min(n, 2000) + i;
    const [level, message, attrs] = LOG_LINES[k % LOG_LINES.length];
    return { time: new Date(logsStart + k * 900).toISOString(), level, message: `${message} #${k}`, attrs };
  });
}
const OFFLINE = new URLSearchParams(location.search).has('offline');
const bootMock = { builtIn: OFFLINE ? [{ index: 1, builtin: true, enabled: true, addr: 'seed1.echofog.example:443', peerId: hex(9), link: '', connected: false, kind: 'addr' }] : [], custom: [], protocol: 2, source: OFFLINE ? { mirrors: 2, mirror: 0, error: 'network' } : { mirrors: 2, mirror: 1, host: 'mirror.example', at: Math.floor(Date.now() / 1000), updated: Math.floor(Date.now() / 1000) - 3600, version: '0.3.0' } };
const min = 60 * 1000;

// --- event bus (window.runtime) ---------------------------------------------------------------
const listeners = new Map();
const runtimeImpl = {
  EventsOnMultiple(name, cb) {
    if (!listeners.has(name)) listeners.set(name, new Set());
    listeners.get(name).add(cb);
    return () => listeners.get(name)?.delete(cb);
  },
  EventsOff(...names) { names.forEach((n) => listeners.delete(n)); },
  EventsOffAll() { listeners.clear(); },
  EventsEmit(name, ...args) { (listeners.get(name) || []).forEach((cb) => cb(...args)); },
};
const emit = (name, data) => setTimeout(() => runtimeImpl.EventsEmit(name, data), 0);
window.runtime = new Proxy(runtimeImpl, { get: (t, k) => t[k] || (() => undefined) });

// --- fake data ------------------------------------------------------------------------------------
const contacts = [
  { peer_id: ALICE, pub_key: 'pa', alias: NAMES[ALICE], is_online: true },
  { peer_id: BOB, pub_key: 'pb', alias: NAMES[BOB], is_online: true },
  { peer_id: CAROL, pub_key: 'pc', alias: NAMES[CAROL], is_online: false },
];
const sec = (ms) => Math.floor(ms / 1000);
const dm = {
  [ALICE]: [
    [false, 'Hey! Did you see the new relay trees? 4K60 between three of us without a server', now - 26 * 60 * min],
    [true, 'Yes, the 10-node test passed this morning', now - 26 * 60 * min + 2 * min],
    [true, 'Heal time after a relay crash is about a second now', now - 26 * 60 * min + 3 * min],
    [false, 'Nice. Want to jump on a call and I share my screen?', now - 12 * min],
    [false, 'I have the launch checklist open', now - 11 * min],
    [true, 'Sure, calling you in a sec', now - 2 * min, true],
  ],
  [BOB]: [[false, 'Pushed the TON wallet draft, take a look when you can', now - 3 * 60 * min]],
  [CAROL]: [[true, 'See you tomorrow', now - 2 * 24 * 60 * min]],
};
const history = Object.fromEntries(Object.entries(dm).map(([peer, list]) => [peer, list.map(([mine, text, ts, pending], i) => ({
  id: `${peer.slice(0, 4)}-${i}`, text, timestamp: sec(ts), is_mine: mine, sender_id: mine ? SELF : peer, target_id: mine ? peer : SELF, pending: !!pending,
}))]));
// a few more days of Alice: links, files, enough text to search through
history[ALICE].unshift(
  { id: 'al-old-1', text: 'Morning! The relay docs are at https://github.com/echofog/echofog/blob/main/docs/relay.md, and the anti-DPI notes at www.example.org/anti-dpi.', timestamp: sec(now - 3 * 24 * 60 * min), is_mine: false, sender_id: ALICE, target_id: SELF },
  { id: 'al-old-2', text: 'Thanks, reading the relay part now', timestamp: sec(now - 3 * 24 * 60 * min + 4 * min), is_mine: true, sender_id: SELF, target_id: ALICE },
  { id: 'al-old-3', text: 'This one is not a link: javascript:alert(1), neither is file:///C:/Windows', timestamp: sec(now - 3 * 24 * 60 * min + 6 * min), is_mine: false, sender_id: ALICE, target_id: SELF },
  { id: 'al-y-1', text: 'Here are the screenshots from the relay test', timestamp: sec(now - 30 * 60 * min), is_mine: false, sender_id: ALICE, target_id: SELF },
);
// a stranger who wrote first: a message request, not a contact
history[DAVE] = [{ id: 'dv-1', text: 'Hi! Got your key in the EchoFog channel. Could you share your exit with me?', timestamp: sec(now - 40 * min), is_mine: false, sender_id: DAVE, target_id: SELF }];
const privacyMock = {
  privacy: { messages: 'everyone', calls: 'contacts' },
  blocked: [],
  requests: [{ peer_id: DAVE, pub_key: 'pd', first: sec(now - 40 * min), last: sec(now - 40 * min), count: 1 }],
};

const fileMsg = (id, mine, peer, fid, name, size, ts) => ({
  id, type: 4, text: name, timestamp: sec(ts), is_mine: mine, sender_id: mine ? SELF : peer, target_id: mine ? peer : SELF,
  metadata: JSON.stringify({ file_name: name, file_size: size, custom: { fid, root: 'ab'.repeat(32) } }),
});
const MB = 1 << 20;
const fxNamed = {
  shots: { id: 'fx01shots', peer: ALICE, dir: 'in', name: 'relay-test-screenshots.zip', size: 48 * MB + 1234, state: 'done', path: 'C:/Users/demo/Downloads/EchoFog/relay-test-screenshots.zip', done: 48 * MB + 1234, rate: 0, stalled: false, created: now - 29 * 60 * min },
  build: { id: 'fx02build', peer: ALICE, dir: 'in', name: 'EchoFog-rc2-windows.zip', size: 612 * MB, state: 'offered', path: '', done: 0, rate: 0, stalled: false, created: now - 9 * min },
  notes: { id: 'fx03notes', peer: ALICE, dir: 'out', name: 'launch-notes.pdf', size: 3 * MB + 77, state: 'done', path: 'C:/Users/demo/Documents/launch-notes.pdf', done: 3 * MB + 77, rate: 0, stalled: false, created: now - 8 * min },
  video: { id: 'fx04video', peer: BOB, dir: 'out', name: 'demo-call-4k.mp4', size: 1.4 * 1024 * MB, state: 'active', path: 'C:/Users/demo/Videos/demo-call-4k.mp4', done: 0.38 * 1024 * MB, rate: 6.2 * MB, stalled: false, created: now - 2 * 60 * min },
  setup: { id: 'fx05setup', peer: CAROL, dir: 'in', name: 'setup.exe', size: 9 * MB, state: 'done', path: 'C:/Users/demo/Downloads/EchoFog/setup.exe', done: 9 * MB, rate: 0, stalled: false, created: now - 2 * 24 * 60 * min },
};
const fx = Object.fromEntries(Object.values(fxNamed).map((t) => [t.id, t]));
history[ALICE].splice(4, 0, fileMsg('al-f-1', false, ALICE, 'fx01shots', fxNamed.shots.name, fxNamed.shots.size, now - 29 * 60 * min));
history[ALICE].push(
  fileMsg('al-f-2', false, ALICE, 'fx02build', fxNamed.build.name, fxNamed.build.size, now - 9 * min),
  fileMsg('al-f-3', true, ALICE, 'fx03notes', fxNamed.notes.name, fxNamed.notes.size, now - 8 * min),
);
history[ALICE].sort((a, b) => a.timestamp - b.timestamp);
history[BOB].push(fileMsg('bo-f-1', true, BOB, 'fx04video', fxNamed.video.name, fxNamed.video.size, now - 2 * 60 * min));
history[CAROL].unshift(fileMsg('ca-f-1', false, CAROL, 'fx05setup', fxNamed.setup.name, fxNamed.setup.size, now - 2 * 24 * 60 * min));
const pushFx = (t) => { fx[t.id] = t; emit('file:transfer', { ...t }); };
// runs a transfer to the end, a few percent at a time; a peer that "drops" midway stalls for a while
function runFx(t, { stallAt = 0 } = {}) {
  const step = () => {
    if (t.state !== 'active') return;
    if (stallAt && t.done >= t.size * stallAt && !t.stalledOnce) {
      t.stalledOnce = true;
      Object.assign(t, { stalled: true, rate: 0 });
      pushFx(t);
      setTimeout(() => { t.stalled = false; step(); }, 3500);
      return;
    }
    t.rate = Math.round((5 + Math.random() * 4) * MB);
    t.done = Math.min(t.size, t.done + t.rate / 4);
    if (t.done >= t.size) Object.assign(t, { state: 'done', rate: 0, path: t.path || 'C:/Users/demo/Downloads/EchoFog/' + t.name });
    pushFx(t);
    if (t.state === 'active') setTimeout(step, 250);
  };
  setTimeout(step, 250);
}
setTimeout(() => runFx(fxNamed.video), 1500);
// the mock wall: 32 x 32, a few pixels painted already
const wallMock = { side: 32, nextAt: 0, frames: [] };
for (let i = 0; i < 40; i++) wallMock.frames.push({ x: (i * 7) % 32, y: (i * 11) % 32, c: (i * 5) % 16, a: 'peer', t: Date.now() - (40 - i) * 60000 });

const savedMock = [
  { id: `d:${ALICE}/al-old-1`, chatId: 'd:' + ALICE, chatName: NAMES[ALICE], msgId: 'al-old-1', sender: NAMES[ALICE], mine: false, text: history[ALICE][0].text, ts: now - 3 * 24 * 60 * min, savedAt: now - 60 * min },
];
const RISKY = /\.(exe|msi|bat|cmd|com|scr|ps1|vbs|js|jar|lnk|reg|dll|hta|iso)$/i;
const dropped = {};
function takeDropped(token) {
  const p = dropped[token];
  delete dropped[token];
  if (!p) throw new Error('this file was not chosen in this window, or the choice has expired');
  return p;
}
function offerFile(pub, path) {
  const c = contacts.find((x) => x.pub_key === pub);
  if (!c) throw new Error('unknown contact');
  const name = String(path).split(/[\\/]/).pop();
  const id = 'fx' + Date.now();
  const t = { id, peer: c.peer_id, dir: 'out', name, size: Math.round((20 + Math.random() * 300) * MB), state: 'offered', path, done: 0, rate: 0, stalled: false, created: Date.now() };
  const msg = fileMsg('m' + id, true, c.peer_id, id, name, t.size, Date.now());
  history[c.peer_id] = [...(history[c.peer_id] || []), msg];
  pushFx(t);
  logFile('d:' + c.peer_id, SELF, msg.metadata, name);
  // the contact accepts after a moment (and, for the demo, briefly drops offline midway)
  setTimeout(() => { t.state = 'active'; pushFx(t); runFx(t, { stallAt: 0.45 }); }, 1800);
  return { ...t };
}

const groupMsgs = [
  [ALICE, 'Release candidate is building, ETA 20 minutes', now - 50 * min],
  [BOB, 'Node runner guide is updated with the Docker one-liner', now - 41 * min],
  [BOB, 'Also added the price-per-GB section', now - 40 * min],
  [SELF, 'Great. Let us do a quick voice sync at 18:00', now - 30 * min],
  [CAROL, 'Works for me', now - 29 * min],
].map(([from, text, ts], i) => ({ id: 'g' + i, sender: from, text, timestamp: ts, isMine: from === SELF, delivered: 4, failed: 0 }));
// files posted in the group: one offer to every member, each pulls it from the sender
const GROUP = 'grp_launch';
const groupFx = {
  deck: { id: 'gfx01deck', peer: ALICE, group: GROUP, dir: 'in', name: 'launch-deck-v3.pdf', size: 18 * MB + 512, state: 'offered', path: '', done: 0, rate: 0, stalled: false, created: now - 35 * min },
  logs: { id: 'gfx02logs', peer: BOB, group: GROUP, dir: 'in', name: 'relay-logs-oct.tar.gz', size: 74 * MB, state: 'done', path: 'C:/Users/demo/Downloads/EchoFog/relay-logs-oct.tar.gz', done: 74 * MB, rate: 0, stalled: false, created: now - 39 * min },
  build: { id: 'gfx03build', peer: '', group: GROUP, dir: 'out', name: 'EchoFog-rc2-setup.exe', size: 96 * MB, state: 'active', path: 'C:/Users/demo/Builds/EchoFog-rc2-setup.exe', done: 41 * MB, rate: 7 * MB, stalled: false, members: 4, delivered: 2, fetching: 1, created: now - 25 * min },
};
Object.values(groupFx).forEach((t) => { fx[t.id] = t; });
const groupFileMsg = (t, from, ts) => ({ id: 'gm-' + t.id, sender: from, text: t.name, timestamp: ts, isMine: from === SELF, delivered: 4, failed: 0, file: { id: t.id, name: t.name, size: t.size } });
groupMsgs.push(groupFileMsg(groupFx.deck, ALICE, now - 35 * min), groupFileMsg(groupFx.logs, BOB, now - 39 * min), groupFileMsg(groupFx.build, SELF, now - 25 * min));
groupMsgs.sort((a, b) => a.timestamp - b.timestamp);
// the member downloading our build finishes; nobody else is fetching then
function runGroupShare(t) {
  const step = () => {
    if (t.state !== 'active' || !t.fetching) return;
    t.done = Math.min(t.size, t.done + t.rate / 4);
    if (t.done >= t.size) Object.assign(t, { delivered: t.delivered + 1, fetching: 0, rate: 0 });
    pushFx(t);
    if (t.fetching) setTimeout(step, 250);
  };
  setTimeout(step, 250);
}
setTimeout(() => runGroupShare(groupFx.build), 2000);
function postGroupFile(groupId, path, channel = '', thread = '') {
  const name = String(path).split(/[\/]/).pop();
  const id = 'gfx' + Date.now();
  const t = { id, peer: '', group: groupId, dir: 'out', name, size: Math.round((5 + Math.random() * 80) * MB), state: 'offered', path, done: 0, rate: 0, stalled: false, members: groupMembers.length - 1, delivered: 0, fetching: 0, created: Date.now() };
  const m = groupFileMsg(t, SELF, Date.now());
  groupMsgs.push(m);
  pushFx(t);
  logFile('g:' + groupId, SELF, JSON.stringify({ group_file: { id, name, size: t.size } }), name, { channel: channel || undefined, thread: thread || undefined });
  // two members start downloading after a moment
  setTimeout(() => { Object.assign(t, { state: 'active', fetching: 2, rate: 6 * MB }); pushFx(t); runGroupShare(t); }, 1500);
  return { ...m };
}

const rewindMock = { behind: 0 };
const lanMock = { mode: 'auto', own: true };
const anonMock = { mode: 'relay', wallet: false, running: 'relay' };

const qualities = [
  ['360p30', '360p 30 fps', 640, 360, 30, 1000], ['720p30', '720p 30 fps', 1280, 720, 30, 3000], ['720p60', '720p 60 fps', 1280, 720, 60, 6000],
  ['1080p30', '1080p 30 fps', 1920, 1080, 30, 7000], ['1080p60', '1080p 60 fps', 1920, 1080, 60, 12000], ['1080p120', '1080p 120 fps', 1920, 1080, 120, 20000],
  ['1080p144', '1080p 144 fps', 1920, 1080, 144, 24000], ['1440p60', '1440p 60 fps', 2560, 1440, 60, 20000], ['1440p120', '1440p 120 fps', 2560, 1440, 120, 32000],
  ['1440p144', '1440p 144 fps', 2560, 1440, 144, 38000],
  ['2160p30', '4K 30 fps', 3840, 2160, 30, 20000], ['2160p60', '4K 60 fps', 3840, 2160, 60, 35000],
].map(([id, label, width, height, fps, bitrateKbps]) => ({ id, label, width, height, fps, bitrateKbps, codec: 'h264', fits: bitrateKbps <= 25000 }));

// --- fake call core ---------------------------------------------------------------------------------
const call = { pc: null, members: [], slots: {}, streams: [], painters: [], voices: [], audioCtx: null, timer: null };

// the app's own screen capture: two screens and a few windows; the "Locked" window fails to start,
// to see the fall back to the webview's capture
const screenSources = [
  { id: 'monitor:0', kind: 'monitor', title: 'DISPLAY1', width: 2560, height: 1440, refreshHz: 144, primary: true },
  { id: 'monitor:1', kind: 'monitor', title: 'DISPLAY2', width: 1920, height: 1080, refreshHz: 60 },
  { id: 'window:101', kind: 'window', title: 'Elden Ring', app: 'eldenring.exe', width: 2560, height: 1440 },
  { id: 'window:102', kind: 'window', title: 'echofog – call.service.js', app: 'goland64.exe', width: 1920, height: 1026 },
  { id: 'window:103', kind: 'window', title: 'Locked', app: 'secure.exe', width: 800, height: 600 },
  { id: 'window:104', kind: 'window', title: 'YouTube Music', app: 'chrome.exe', width: 219, height: 30, minimized: true },
];
let nativeMock = null;
function mockThumb(id, i) {
  const c = document.createElement('canvas');
  c.width = 320; c.height = 180;
  const g = c.getContext('2d');
  g.fillStyle = `hsl(${(i * 67) % 360},45%,32%)`; g.fillRect(0, 0, 320, 180);
  g.fillStyle = 'rgba(255,255,255,.85)'; g.font = '20px sans-serif';
  g.fillText(screenSources.find((s) => s.id === id)?.title || id, 14, 96);
  g.fillText(new Date().toLocaleTimeString(), 14, 126);
  return c.toDataURL('image/jpeg', 0.7);
}
function nativeStats() {
  if (!nativeMock) return { active: false };
  const s = (Date.now() - nativeMock.at) / 1000;
  return { active: true, streamId: nativeMock.id, at: Date.now(), captured: Math.floor(s * 138), encoded: Math.floor(s * 119.6), sent: Math.floor(s * 119.5),
    skipped: Math.floor(s * 0.4), keyframes: 1 + Math.floor(s / 20), bytes: Math.floor(s * 4.1e6), packets: Math.floor(s * 3800), encodeSeconds: s * 119.6 * 0.0042,
    width: 2560, height: 1440, sourceWidth: 2560, sourceHeight: 1440, bitrateKbps: 32000, encoder: 'NVIDIA H.264 Encoder MFT', adapter: 'NVIDIA GeForce RTX 3070', hardware: true, pacerDelayMs: 1.6 };
}
const scenes = {
  'alice-screen': { owner: ALICE, kind: 'screen', title: 'launch-checklist.md' },
  'bob-cam': { owner: BOB, kind: 'camera', title: 'Bob' },
  // Alice shares her screen and her camera: her camera sits over her screen for the viewer
  'alice-cam': { owner: ALICE, kind: 'camera', title: 'Alice' },
};

// window.__mockMedia ({ 'alice-screen': url | { src, crop: [x, y, w, h] in 0..1 } }), set before the
// app loads, plays a real clip on a scene instead of the drawn one: for screenshots of the site.
const mediaOf = (key) => {
  const m = window.__mockMedia?.[key];
  if (!m) return null;
  const { src, crop = [0, 0, 1, 1] } = typeof m === 'string' ? { src: m } : m;
  const v = Object.assign(document.createElement('video'), { src, muted: true, loop: true, playsInline: true, autoplay: true });
  v.play().catch(() => {});
  return { v, crop };
};

function painter(canvas) {
  const g = canvas.getContext('2d');
  let scene = null;
  let media = null;
  let t = 0;
  const draw = () => {
    t += 1;
    const { width: w, height: h } = canvas;
    if (media && media.v.readyState >= 2) {
      // the crop of the clip, scaled to cover the canvas
      const { v, crop: [cx, cy, cw, ch] } = media;
      const sw = v.videoWidth * cw;
      const sh = v.videoHeight * ch;
      const k = Math.max(w / sw, h / sh);
      const dw = w / k;
      const dh = h / k;
      g.drawImage(v, v.videoWidth * cx + (sw - dw) / 2, v.videoHeight * cy + (sh - dh) / 2, dw, dh, 0, 0, w, h);
    } else if (!scene) {
      g.fillStyle = '#000';
      g.fillRect(0, 0, w, h);
    } else if (scene.kind === 'screen') {
      g.fillStyle = '#1e1f22';
      g.fillRect(0, 0, w, h);
      g.fillStyle = '#2b2d31';
      g.fillRect(0, 0, w, 44);
      g.fillStyle = '#dbdee1';
      g.font = '600 20px Inter, sans-serif';
      g.fillText(scene.title, 24, 29);
      const lines = ['## Launch checklist', '- [x] Relay trees: 4K60, heal < 1 s', '- [x] Race detector clean', '- [x] Per-speaker audio tracks',
        '- [ ] TON wallet top-up flow', '- [ ] VPN market UI', '- [ ] Store listing'];
      g.font = '22px "JetBrains Mono", monospace';
      lines.forEach((l, i) => {
        g.fillStyle = l.startsWith('##') ? '#5ea1e0' : l.includes('[x]') ? '#7bc862' : '#b5bac1';
        g.fillText(l, 48, 110 + i * 42);
      });
      const cy = 110 + ((Math.floor(t / 30) % lines.length) * 42);
      g.fillStyle = 'rgba(94,161,224,0.15)';
      g.fillRect(36, cy - 28, w - 72, 38);
      g.fillStyle = '#fff';
      g.beginPath();
      g.arc(w * 0.7 + Math.sin(t / 40) * 120, h * 0.72 + Math.cos(t / 33) * 60, 8, 0, Math.PI * 2);
      g.fill();
    } else {
      const grd = g.createLinearGradient(0, 0, w, h);
      grd.addColorStop(0, '#3b2f63');
      grd.addColorStop(1, '#0f3443');
      g.fillStyle = grd;
      g.fillRect(0, 0, w, h);
      g.fillStyle = '#f2c9a0';
      g.beginPath();
      g.arc(w / 2 + Math.sin(t / 50) * 10, h / 2 + 10, h * 0.22, 0, Math.PI * 2);
      g.fill();
      g.fillStyle = '#2b2d31';
      g.fillRect(w / 2 - h * 0.35, h * 0.78, h * 0.7, h * 0.3);
    }
  };
  // setInterval, not requestAnimationFrame: rAF stops in hidden windows and freezes the stream
  setInterval(draw, 33);
  return {
    set(s, key) {
      scene = s;
      media?.v.pause();
      media = s ? mediaOf(key) : null;
    },
  };
}

function voice(ctx, i) {
  const dest = ctx.createMediaStreamDestination();
  const osc = ctx.createOscillator();
  const formant = ctx.createBiquadFilter();
  const gain = ctx.createGain();
  osc.type = 'sawtooth';
  osc.frequency.value = 110 + i * 37;
  formant.type = 'bandpass';
  formant.frequency.value = 900;
  gain.gain.value = 0;
  osc.connect(formant).connect(gain).connect(dest);
  osc.start();
  return { dest, gain, osc };
}

async function joinRoom() {
  const ctx = new AudioContext();
  call.audioCtx = ctx;
  const pc = new RTCPeerConnection();
  call.pc = pc;
  pc.addTransceiver('audio', { direction: 'recvonly' }); // mic
  pc.addTransceiver('video', { direction: 'recvonly' }); // camera
  pc.addTransceiver('video', { direction: 'recvonly' }); // screen
  pc.addTransceiver('audio', { direction: 'recvonly' }); // screen sound
  for (let i = 0; i < 16; i++) {
    const v = voice(ctx, i);
    call.voices.push(v);
    pc.addTransceiver(v.dest.stream.getAudioTracks()[0], { direction: 'sendonly', streams: [v.dest.stream] });
  }
  for (let i = 0; i < 4; i++) {
    const c = document.createElement('canvas');
    c.width = 1280;
    c.height = 720;
    call.painters.push(painter(c));
    const s = c.captureStream(30);
    pc.addTransceiver(s.getVideoTracks()[0], { direction: 'sendonly', streams: [s] });
  }
  // the sound of watched streams (s0..s3): a soft chord, so a muted stream is easy to tell apart
  for (let i = 0; i < 4; i++) {
    const v = voice(ctx, 20 + i);
    v.gain.gain.value = 0.08;
    pc.addTransceiver(v.dest.stream.getAudioTracks()[0], { direction: 'sendonly', streams: [v.dest.stream] });
  }
  const offer = await pc.createOffer();
  await pc.setLocalDescription(offer);
  await new Promise((r) => (pc.iceGatheringState === 'complete' ? r() : pc.addEventListener('icegatheringstatechange', () => pc.iceGatheringState === 'complete' && r())));
  return pc.localDescription.sdp;
}

// the tile backgrounds people chose (Bob's is under his camera)
const backdrops = { [ALICE]: 'matrix', [BOB]: 'stars', [CAROL]: 'waves', [DAVE]: 'cubes' };

function roster() {
  const chosen = Object.fromEntries(call.members.filter((p) => backdrops[p]).map((p) => [p, backdrops[p]]));
  return { callId: 'room_demo', self: SELF, coordinator: SELF, members: call.members, streams: call.streams.map((s) => s.streamId), backdrops: chosen };
}

async function submitAnswer(sdp) {
  await call.pc.setRemoteDescription({ type: 'answer', sdp });
  const others = PAIR ? [ALICE] : [ALICE, BOB, CAROL];
  call.members = [SELF, ...others];
  emit('call:roster', roster());
  others.forEach((peer, i) => {
    call.slots['a' + i] = { kind: 'audio', peer, streamId: 'voice' };
    emit('call:media_slot', { slot: 'a' + i, kind: 'audio', peer, streamId: 'voice', active: true });
  });
  if (!PAIR) setTimeout(() => announce('bob-cam', 'camera', 1280, 720, 30, '720p30'), 600);
  setTimeout(() => announce('alice-cam', 'camera', 1280, 720, 30, '720p30'), 1000);
  setTimeout(() => announce('alice-screen', 'screen', 2560, 1440, 60, '1440p60'), 1400);
  if (!PAIR) setTimeout(() => {
    call.members = [...call.members, DAVE];
    emit('call:roster', roster());
  }, 2500);
  // people take turns talking
  let turn = 0;
  call.timer = setInterval(() => {
    turn = (turn + 1) % 6;
    call.voices.forEach((v, i) => v.gain.gain.setTargetAtTime(i === turn % 3 && turn < 5 ? 0.25 : 0, call.audioCtx.currentTime, 0.05));
  }, 1600);
}

function announce(streamId, mediaType, width, height, fps, qualityId) {
  const st = { streamId, broadcaster: scenes[streamId].owner, mediaType, bitrate: 0, width, height, fps, codec: 'h264', qualityId };
  call.streams.push(st);
  emit('call:stream_announced', st);
}

function watch(streamId) {
  const used = Object.keys(call.slots).filter((k) => k.startsWith('v'));
  const slot = 'v' + [0, 1, 2, 3].find((i) => !used.includes('v' + i));
  call.slots[slot] = { kind: 'video', peer: scenes[streamId]?.owner, streamId };
  call.painters[Number(slot.slice(1))].set(scenes[streamId] || null, streamId);
  setTimeout(() => emit('call:media_slot', { slot, kind: 'video', peer: scenes[streamId]?.owner, streamId, active: true }), 300);
  // screens come with their sound, on the stream sound slot of the same number
  if (scenes[streamId]?.kind === 'screen') {
    const s = 's' + slot.slice(1);
    call.slots[s] = { kind: 'streamaudio', peer: scenes[streamId]?.owner, streamId };
    setTimeout(() => emit('call:media_slot', { slot: s, kind: 'streamaudio', peer: scenes[streamId]?.owner, streamId, active: true }), 300);
  }
}

function unwatch(streamId) {
  for (const slot of Object.keys(call.slots).filter((k) => call.slots[k].streamId === streamId && (k.startsWith('v') || k.startsWith('s')))) {
    const kind = call.slots[slot].kind;
    delete call.slots[slot];
    emit('call:media_slot', { slot, kind, peer: '', streamId, active: false });
  }
}

function leave() {
  clearInterval(call.timer);
  call.pc?.close();
  call.audioCtx?.close();
  Object.assign(call, { pc: null, members: [], slots: {}, streams: [], painters: [], voices: [], audioCtx: null, timer: null });
}

// --- App bindings -----------------------------------------------------------------------------------
// the invitation link of a public node, as the address the relay and bootstrap lists keep (core: linkEntry)
const linkEntryMock = (text) => {
  text = text.trim();
  if (!/^echofog:\/\/join\?/i.test(text)) return text;
  const q = new URLSearchParams(text.replace(/^echofog:\/\/join\?/i, ''));
  if (q.get('s')) throw new Error('this is an invitation to a hidden node: join it instead');
  if (!q.get('a')) throw new Error('the link names no address to reach the node at');
  return q.get('a') + '/' + (q.get('id') || '').toLowerCase();
};
// "remember on this computer": ?remembered opens 'demo' without the password (payments then ask the
// password "demo"); ?remembered=foreign|stale|damaged|failed shows the password screen with that reason
const rememberMock = (() => {
  const v = new URLSearchParams(location.search).get('remembered');
  return { arg: v, enabled: v === '', askPayments: true, gate: false, tried: false };
})();
// "start with Windows": ?autostart starts it on; ?autostart=other has Windows start another copy,
// ?autostart=blocked has it switched off in the Windows startup apps
// ?v2: the build runs on protocol 2 (the screens of protocol 2 show: exit access, notices, entry nodes)
const V2 = new URLSearchParams(location.search).has('v2');
const protocolMock = { running: V2 ? 2 : 1, next: V2 ? 2 : 1 };
const namesMock = { own: {}, weekly: false };
const autostartMock = (() => {
  const v = new URLSearchParams(location.search).get('autostart');
  return { on: v === '' || v === 'other', other: v === 'other', blocked: v === 'blocked' };
})();
// Settings → Storage (STORE-1): sizes that change when the cache is cleared or its limit is lowered.
// ?storage=empty has nothing received yet.
const storageMock = (() => {
  const MBx = 1024 * 1024;
  const empty = new URLSearchParams(location.search).get('storage') === 'empty';
  const st = {
    media: empty ? 0 : 1710 * MBx, history: empty ? 0 : 214 * MBx, voice: empty ? 0 : 38 * MBx, db: empty ? 12 * MBx : 96 * MBx, logs: 5 * MBx,
    limit: 2 * 1024 * MBx, auto: 0, voiceAuto: true,
    chats: empty ? [] : [['d:' + ALICE, 612 * MBx, 9], ['g:demo-group', 540 * MBx, 21], ['d:' + BOB, 322 * MBx, 4], ['d:' + CAROL, 150 * MBx, 6], ['d:' + DAVE, 86 * MBx, 2]],
  };
  const total = () => st.media + st.history + st.voice + st.db + st.logs;
  return {
    GetStorageUsage: () => ({
      history: st.history, media: st.media, voice: st.voice, logs: st.logs, db: st.db, total: total(),
      mediaFiles: st.chats.reduce((n, c) => n + c[2], 0),
      chats: st.chats.map(([chatId, bytes, files]) => ({ chatId, bytes, files })),
      downloadDir: 'C:/Users/demo/Downloads/EchoFog', mediaLimit: st.limit, autoDownloadMax: st.auto, voiceAutoDownload: st.voiceAuto,
    }),
    SetMediaLimit: (n) => {
      st.limit = n;
      // over the new limit the files opened longest ago go first (the last chats of the list stand for them)
      while (st.media > n && st.chats.length) { const c = st.chats.pop(); st.media -= c[1]; }
      return null;
    },
    SetAutoDownload: (n) => { st.auto = n; return null; },
    SetVoiceAutoDownload: (on) => { st.voiceAuto = on; return null; },
    ClearMediaCache: () => { const r = { files: st.chats.reduce((n, c) => n + c[2], 0), bytes: st.media }; st.media = 0; st.chats = []; return r; },
    PinFile: () => null,
    OpenDownloadDir: () => { console.info('[mock] open the download folder'); return null; },
  };
})();
const voiceClips = new Map(); // recordings of this page, by message id
const mockDrafts = new Map(); // drafts of this page
const impl = {
  GetProfiles: () => ['demo'],
  AppVersion: () => '0.1.0',
  // no update by default, so a preview never shows a banner that looks real;
  // ?update=github: a newer GitHub release (protocol 1); ?update=manifest|important: protocol 2, from its signed manifest
  CheckForUpdate: () => {
    const u = new URLSearchParams(location.search).get('update');
    const base = { current: '0.1.0', latest: '0.1.1', url: 'https://github.com/AdmiralCore/EchoFog/releases/tag/v0.1.1', newer: true };
    if (!u) return { current: '0.1.0', newer: false };
    return u === 'github' ? base : { ...base, manifest: true, important: u === 'important', components: ['app', 'core'] };
  },
  SelectProfile: () => null,
  // ?mock&fresh walks the first-run path: create, recovery phrase, access choice
  IsRegistered: () => !new URLSearchParams(location.search).has('fresh'),
  // the app password to delete a profile in the preview is "demo"; anything else is refused
  DeleteProfile: (_name, pw) => { if (pw !== 'demo') throw new Error('wrong app password'); return null; },
  // ?mock&damaged shows the removal of a profile whose key file does not read
  ProfileKeyDamaged: () => new URLSearchParams(location.search).has('damaged'),
  DeleteDamagedProfile: () => null,
  Login: () => null,
  Register: () => 'abandon ability able about above absent absorb abstract absurd abuse access accident',
  CheckRecoveryPhrase: (p) => {
    const w = p.trim().toLowerCase().split(/\s+/).filter(Boolean);
    if (w.length !== 12 && w.length !== 24) return `a recovery phrase has 12 or 24 words, this one has ${w.length}`;
    const bad = w.findIndex((x) => !/^[a-z]{3,8}$/.test(x));
    return bad >= 0 ? `word ${bad + 1} is not in the recovery word list: check its spelling` : '';
  },
  StartNode: () => null,
  GetMyID: () => SELF,
  GetMyPubKey: () => hex(11),
  Logout: () => null,
  AutoUnlock: () => {
    const m = rememberMock;
    const none = { profile: '', unlocked: false, reason: '', error: '' };
    if (m.tried || m.arg === null) { m.tried = true; return none; }
    m.tried = true;
    if (m.arg) return { ...none, profile: 'demo', reason: m.arg, error: m.arg === 'failed' ? 'the database is open in another copy of EchoFog' : '' };
    m.gate = m.askPayments;
    return { ...none, profile: 'demo', unlocked: true };
  },
  GetRememberedUnlock: () => ({ supported: true, enabled: rememberMock.enabled, askPayments: rememberMock.enabled && rememberMock.askPayments,
    paymentGate: rememberMock.gate || (rememberMock.enabled && rememberMock.askPayments) }),
  RememberUnlock: (pw, ask) => { if (pw !== 'demo') throw new Error('wrong app password'); Object.assign(rememberMock, { enabled: true, askPayments: ask, gate: ask }); return null; },
  ForgetUnlock: () => { rememberMock.enabled = false; return null; },
  Lock: () => { rememberMock.gate = false; return null; },
  AuthorizePayment: (pw) => { if (pw !== 'demo') throw new Error('wrong app password'); return null; },
  // the preview's password stays "demo": a change is only checked, not kept
  ChangePassword: (old) => new Promise((r, j) => setTimeout(() => (old === 'demo' ? r(null) : j(new Error('wrong app password'))), 700)),
  GetAutostart: () => ({ supported: true, enabled: autostartMock.on, blocked: autostartMock.blocked,
    program: autostartMock.on && autostartMock.other ? 'C:\\Users\\demo\\Downloads\\EchoFog-old.exe' : '' }),
  // ?v2&blocked: protocol 2 started no network because of the profile's proxy
  GetProtocol: () => ({ running: protocolMock.running, next: protocolMock.next, blocked: new URLSearchParams(location.search).has('blocked') }),
  GetContactLink: () => ({ link: 'echofog://join?v=2&card=Zm9yIHRoZSBwcmV2aWV3IG9ubHk', webLink: '', expiresAt: 0 }),
  SetProtocol: (n) => { protocolMock.next = n; return null; },
  SetAutostart: (on) => { Object.assign(autostartMock, { on, other: false, blocked: false }); return null; },
  // ?offline: no peers, to see the offline banner and the bootstrap card
  GetNetworkStatus: () => (OFFLINE && !bootMock.custom.some((n) => n.connected) ? { peerCount: 0, bytesRx: 0, bytesTx: 0, status: 'OFFLINE' } : { peerCount: 7, bytesRx: 0, bytesTx: 0, status: 'ONLINE' }),
  // logs: a new line every 0.9 s, levels mixed
  GetLogs: () => logsMock(),
  ConnectionReport: () => ({
    version: 'v0.1.0', country: 'UA', provider: 'Kyivstar',
    full: 'EchoFog connection report — full, NOT for publication (mock)',
    text: `EchoFog connection report — no addresses, IDs, links or contacts
app: v0.1.0  protocol: 102  os: windows/amd64
country: UA
nat: cone  port mapped: no  reachable from outside: no (nomap)
transport: auto  QUIC (UDP) gets through here: yes
links: 6 (quic-reality 2, quic 3, tcp 1)
guard mode: auto, active, 2 of 3 guards up, 1 pinned relay(s)
proxy: none  calls: auto  access: public  region-aware obfs: no
vpn: connected, exit ok, tunnel ready  whole computer: no  kill switch: yes  blocked: no
recent problems (the last 1 warnings and errors, cleaned):
  12:01:03 WARN guard not reachable err=i/o timeout
`,
  }),
  SaveConnectionReport: () => 'C:/Users/demo/echofog-report-mock.txt',
  OpenLogFolder: () => {},
  BuildDevReport: () => 'C:/Users/demo/Desktop/echofog-dev-report-mock.zip',
  ShowDevReport: () => {},
  SaveStreamLog: (name) => 'C:/Users/demo/' + name,
  // ?crash: the last run crashed
  LastCrash: () => (new URLSearchParams(location.search).has('crash') ? {
    reason: 'panic: runtime error: invalid memory address or nil pointer dereference',
    where: 'github.com/echofog/echofog-core/internal/services/call/media.(*Dispatcher).recoverFragments (media/dispatcher.go:412)',
    text: `panic: runtime error: invalid memory address or nil pointer dereference
[signal 0xc0000005 code=0x0 addr=0x18 pc=0x7ff6b1c2]

goroutine 112 [running]:
github.com/echofog/echofog-core/internal/services/call/media.(*Dispatcher).recoverFragments(0x0, {0xc0001, 0x4})
	media/dispatcher.go:412 +0x52
created by github.com/echofog/echofog-core/pkg/node.(*Node).Start in goroutine 1
	node/node.go:700 +0x1a5`,
    version: '0.2.0', os: 'windows/amd64',
  } : null),
  ForgetLastCrash: () => {},
  SaveCrashReport: () => 'C:/Users/demo/echofog-crash-mock.txt',
  GetLogsText: () => logsMock().map((e) => `${e.time} ${e.level.toUpperCase()} ${e.message}`).join('\n'),
  ExportLogs: () => 'C:/Users/demo/echofog-logs-mock.txt',
  GetBootstrapNodes: () => ({ ...bootMock, peers: OFFLINE && !bootMock.custom.some((n) => n.connected) ? 0 : 7 }),
  GetCountry() {
    // ?country=XX is what the node finds by itself; ?country=none is a node that finds nothing (the banner and the question)
    const q = (new URLSearchParams(location.search).get('country') || 'RU').toUpperCase();
    const found = q === 'NONE' ? '' : q;
    if (this.countryChoice) return { protocol: 2, code: this.countryChoice, source: this.countryChoice === 'none' ? 'unknown' : 'set', detected: this.countryChoice === 'none' ? '' : this.countryChoice, auto: found };
    // ?country=none&suggested=DE: one network reports an address, the node only suggests its country (the question)
    const suggested = found ? '' : (new URLSearchParams(location.search).get('suggested') || '').toUpperCase();
    return { protocol: 2, code: '', source: found ? 'auto' : 'unknown', detected: found, auto: found, suggested };
  },
  SetCountry(c) { this.countryChoice = c || ''; },
  volunteerMock: { protocol: 2, enabled: false, alwaysOn: false, checked: false, offer: false, failed: [], diskMB: 200, trafficMB: 1024, published: false, drainUntil: 0 },
  GetVolunteer() { return { ...this.volunteerMock, checked: false, offer: false, failed: [] }; },
  CheckVolunteer(alwaysOn) {
    this.volunteerMock.alwaysOn = alwaysOn;
    return { ...this.volunteerMock, checked: true, offer: alwaysOn, failed: alwaysOn ? [] : ['always-on'] };
  },
  SetVolunteer(on, diskMB, trafficMB) {
    Object.assign(this.volunteerMock, { enabled: on, diskMB: diskMB || this.volunteerMock.diskMB, trafficMB: trafficMB || this.volunteerMock.trafficMB, drainUntil: on ? 0 : Math.floor(Date.now() / 1000) + 30 * 86400 });
    return this.GetVolunteer();
  },
  guardMock: undefined,
  pinnedMock: [],
  GetGuardStatus() {
    this.guardMock ??= 'auto';
    // ?country=DE: the app is placed in a country that does not censor, so "auto" stands down
    const country = (new URLSearchParams(location.search).get('country') || 'RU').toUpperCase();
    const stoodDown = this.guardMock === 'auto' && !this.pinnedMock.length && !['RU', 'BY', 'IR', 'CN'].includes(country);
    const active = this.guardMock !== 'off' && !stoodDown;
    const pinnedGuards = active
      ? this.pinnedMock.map((p) => ({ peerId: p.peerId, addr: p.addr, connected: true, pinned: true }))
      : [];
    return {
      mode: this.guardMock, active, country, stoodDown, wanted: active ? 3 : 0,
      connected: active ? 2 + pinnedGuards.length : 0,
      guards: active ? [
        ...pinnedGuards,
        { peerId: '5f0909b6648e4adbc08c4d89d9d31ed21d2349ba01ba3cddbea34ef9af2a324d', connected: true },
        { peerId: '98466572ebb322301eec59937bebc6677023c909471344ff493d036dbb9f8ad0', connected: true },
      ] : [],
      pinned: this.pinnedMock.map((p) => ({ ...p })),
    };
  },
  SetGuardMode(mode) { this.guardMock = mode; },
  proxyMock: { proxy: '', callRoute: 'auto', running: '', runningRoute: 'auto', runningCallRoute: 'auto' },
  GetProxySettings() {
    const m = this.proxyMock;
    return { ...m, restart: m.proxy !== m.running || m.callRoute !== (m.runningRoute || 'auto') };
  },
  SetProxySettings(proxy, callRoute) {
    const p = proxy.replace(/^socks5h?:\/\//i, '');
    if (p && !/^[^:]+:\d+$/.test(p)) throw new Error(`"${p}" is not host:port (for Tor Browser: 127.0.0.1:9150)`);
    this.proxyMock = { ...this.proxyMock, proxy: p, callRoute };
  },
  CheckProxy(addr) {
    if (addr.endsWith(':9150')) return;
    throw new Error(`through the proxy ${addr}: dial tcp ${addr}: connectex: No connection could be made because the target machine actively refused it.`);
  },
  PinGuard(entry) {
    const m = /^(?:echofog:\/\/relay\/)?(.+:\d+)\/([0-9a-f]{64})\/?(?:\?.*sni=([^&]+))?/i.exec(linkEntryMock(entry));
    if (!m) throw new Error('a relay address needs the peer ID at the end: host:port/<64 hex characters>');
    if (!m[3]) throw new Error('a pinned relay needs a cover site (sni) so the node can reach it in disguise');
    const peerId = m[2].toLowerCase();
    if (this.pinnedMock.some((p) => p.peerId === peerId)) return;
    this.pinnedMock = [...this.pinnedMock, { peerId, addr: m[1], link: 'echofog://relay/' + m[1] + '/' + peerId, connected: true }];
  },
  UnpinGuard(entry) {
    const m = /([0-9a-f]{64})/i.exec(entry);
    if (!m) return;
    const peerId = m[1].toLowerCase();
    this.pinnedMock = this.pinnedMock.filter((p) => p.peerId !== peerId);
  },

  AddBootstrapNode: (entry) => {
    const m = /^(?:echofog:\/\/relay\/)?(.+:\d+)\/([0-9a-f]{64})\/?$/i.exec(linkEntryMock(entry));
    if (!m) throw new Error('a relay address needs the peer ID at the end: host:port/<64 hex characters>');
    const peerId = m[2].toLowerCase();
    if (!bootMock.custom.some((n) => n.peerId === peerId)) {
      const node = { addr: m[1], peerId, link: 'echofog://relay/' + m[1] + '/' + peerId, connected: false };
      bootMock.custom.push(node);
      setTimeout(() => { node.connected = true; }, 2500);
    }
    return null;
  },
  ForgetRemembered: (id) => { bootMock.remembered = id ? (bootMock.remembered || []).filter((n) => n.id !== id) : []; return null; },
  RemoveBootstrapNode: (entry) => { bootMock.custom = bootMock.custom.filter((n) => !entry.toLowerCase().endsWith(n.peerId)); return null; },
  SetBootstrapNodeEnabled: (index, on) => {
    const n = bootMock.builtIn.find((x) => x.index === index);
    if (!n) throw new Error('no such entry node');
    n.enabled = !!on;
    return null;
  },
  AllowLinkEntry: async () => {},
  CheckBootstrapNode: async (entry) => !!entry && !entry.includes('unreachable'),
  // achievements (docs/protocol/v2/achievements.md): a preview of both unlocked and locked ones
  ChatAchievements: () => ({
    hidden: achieveHiddenMock,
    items: achieveMock.filter((a) => !achieveHiddenMock || a.kind === 'shared'),
  }),
  // the recap of a group (MSG-WRAPPED-1): the same numbers for every period, nobody named
  ChatWrapped: (_group, period) => ({
    period, messages: 1240, hidden: wrappedHiddenMock,
    chatty: { value: 412, mine: !wrappedHiddenMock }, night: { value: 57 },
    meme: { reactions: 31, emoji: '😂' }, combo: { value: 8 },
  }),
  WrappedHidden: () => wrappedHiddenMock,
  SetWrappedHidden: (on) => { wrappedHiddenMock = !!on; return null; },
  AchievementsHidden: () => achieveHiddenMock,
  SetAchievementsHidden: (on) => { achieveHiddenMock = !!on; return null; },
  SaveAchievementCard: (name, b64) => {
    const a = document.createElement('a');
    a.href = 'data:image/png;base64,' + b64;
    a.download = name;
    a.click();
    return name;
  },
  GetSettings: () => ({ ...settingsMock }),
  SetSettings: (v) => { if (v.socketBufferMb < 1 || v.socketBufferMb > 256) throw new Error('socket buffer must be between 1 and 256 MB'); Object.assign(settingsMock, v); return null; },
  AddContactByKey: (key, alias) => {
    // protocol 2 (?v2) adds a contact by a link, protocol 1 by a key
    const ok = V2 ? /^echofog:\/\/join\?/i : /^[0-9a-f]{64}$/i;
    if (!ok.test(key.trim())) throw new Error(V2 ? 'Это не ссылка EchoFog' : 'a contact key is 64 hexadecimal characters');
    const id = hex(contacts.length + 20);
    const c = { peer_id: id, pub_key: V2 ? id : key.trim(), alias, is_online: false };
    contacts.push(c);
    return c;
  },
  DeleteContact: (id) => { contacts.splice(contacts.findIndex((c) => c.peer_id === id), 1); return null; },
  GetSharingStatus: () => ({ ...sharingMock }),
  StartSharing: (cfg) => { Object.assign(sharingMock, { enabled: true, config: { ...cfg, freePeers: cfg.freePeers || sharingMock.config.freePeers }, lastPublish: sec(Date.now()) }); return null; },
  SharingApprove: (id, label) => { const a = sharingMock.access; if (a) { a.waiting = a.waiting.filter((w) => w.id !== id); a.confirmed = [...a.confirmed, { id, label }]; } return null; },
  SharingReject: (id) => { const a = sharingMock.access; if (a) a.waiting = a.waiting.filter((w) => w.id !== id); return null; },
  SharingRevoke: (id) => { const a = sharingMock.access; if (a) a.confirmed = a.confirmed.filter((k) => k.id !== id); return null; },
  SharingOpenFor: (min) => { if (sharingMock.access) sharingMock.access.anyUntil = sec(Date.now()) + min * 60; return null; },
  SharingCloseOpen: () => { if (sharingMock.access) sharingMock.access.anyUntil = 0; return null; },
  SetExitFreePeers: (ids) => { if (ids.some((x) => !HEX64.test(x))) throw new Error('not a peer ID (64 hex characters)'); sharingMock.config.freePeers = [...ids]; return null; },
  // relays: what this computer does for others, its link, and the relays it uses (?nat=1 shows the no-link case)
  GetRelayStatus: () => relayStatus(),
  SetRelaySettings: (r) => {
    if ((r.allowedPeers || []).some((x) => !HEX64.test(x))) throw new Error('not a peer ID (64 hex characters)');
    if (r.listenPort < 0 || r.listenPort > 65535) throw new Error('the listen port must be between 1 and 65535, or 0 for any free port');
    Object.assign(relayMock, { settings: { ...r, server: r.server || r.signalingOnly }, chosen: true });
    return null;
  },
  AddRelay: (link) => {
    const m = /^(?:echofog:\/\/relay\/)?(.+:\d+)\/([0-9a-f]{64})\/?$/i.exec(linkEntryMock(link));
    if (!m) throw new Error('a relay address needs the peer ID at the end: host:port/<64 hex characters>');
    const addr = m[1] + '/' + m[2].toLowerCase();
    if (!relayMock.settings.relays.includes(addr)) relayMock.settings.relays.push(addr);
    relayMock.connectedAt[m[2].toLowerCase()] = Date.now() + 2500;
    return null;
  },
  // access: public or hidden, the invitation link, who joined with it
  GetAccessStatus: () => ({ ...accessMock, link: accessLink(), webLink: 'https://admiralcore.github.io/echofog/join/#' + accessLink().replace(/^echofog:\/\//, ''), joined: accessMock.joined.map((j) => ({ ...j })) }),
  SetAccessMode: (mode) => {
    if (mode !== 'public' && mode !== 'hidden') throw new Error('access mode must be public or hidden');
    accessMock.nextMode = mode === accessMock.mode ? '' : mode;
    return null;
  },
  GetDeviceState: () => ({ devices: 1, primary: true, readOnly: false }),
  GetDevices: () => [{ label: 'Desktop', primary: true, this: true, added: Date.now() - 86400000 }, { id: 'ed01', label: 'Phone', primary: false, this: false, added: Date.now() - 3600000 }],
  LinkDeviceScan: (text) => { if (!String(text).trim().startsWith('echofog://link/1')) throw new Error('not a link from a device'); return '482 913'; },
  LinkDeviceConfirm: (yes, code) => { if (yes && String(code).replace(/\D/g, '') !== '482913') throw new Error('Цифры не совпадают — проверьте код на другом устройстве'); return null; },
  LinkGuestStart: (pass) => { if (String(pass).length < 8) throw new Error('the password is too short'); return 'echofog://link/1?d=demo&k=demo&n=demo&e=9999999999'; },
  LinkGuestMatched: () => null,
  LinkGuestState: () => ({ code: '482913', done: false }),
  LinkGuestCancel: () => null,
  MakeDevicePrimary: () => null,
  TakeOverAccount: () => null,
  RevokeDevice: () => null,
  WipeRevokedDevice: () => null,
  RotateAccessSecret: () => { accessMock.secret = randomSecret(); return accessLink(); },
  RemoveJoinedPeer: (id) => { accessMock.joined = accessMock.joined.filter((j) => j.peerId !== id); return null; },
  ParseInvite: (link) => {
    const q = new URLSearchParams(link.trim().replace(/^echofog:\/\/join\?/i, ''));
    // protocol 2: a card link; "srv=1" stands for a card with the server role (the mock reads no card)
    if (protocolMock.running === 2 && q.get('v') === '2') return { peerId: hex(32), private: q.has('s'), protocol: 2, server: q.get('srv') === '1' };
    if (Number(q.get('v')) > 1) throw new Error('the link was made by a newer version of the app: update it');
    if (q.get('net') !== 'echofog') throw new Error(`the link is for the network "${q.get('net')}", this app is for another one`);
    if (!HEX64.test(q.get('id') || '')) throw new Error('broken invitation link: bad node id');
    return { peerId: q.get('id').toLowerCase(), private: !!q.get('s'), addrs: q.getAll('a').length, relays: q.getAll('r').length, protocol: Number(q.get('p')) || 0, server: q.get('srv') === '1', sni: q.get('sni') || '' };
  },
  JoinInvite: (link) => new Promise((r) => setTimeout(() => r((/[?&]id=([0-9a-f]{64})/i.exec(link) || [])[1] || ''), 500)),
  TakeStartLink: () => new URLSearchParams(location.search).get('link') || '',
  StartVPNVia: (target) => new Promise((r, j) => setTimeout(() => {
    const m = /^echofog:\/\/join\?/i.test(target.trim()) ? /[?&]id=([0-9a-f]{64})/i.exec(target) : /([0-9a-f]{64})\/?$/i.exec(target.trim());
    if (!m) return j(new Error('a relay address needs the peer ID at the end: host:port/<64 hex characters>'));
    Object.assign(vpnMock, { running: true, listenAddr: '127.0.0.1:1080', tunnelReady: true, tunnelNotice: '', exitState: 'ok', relayPeerId: m[1].toLowerCase() });
    emit('vpn:started', {});
    r(null);
  }, 700)),
  StopSharing: () => { sharingMock.enabled = false; return null; },
  MeasureUploadCapacity: () => new Promise((r) => setTimeout(() => r(38400), 700)),
  RefreshExitNodes: () => new Promise((r) => setTimeout(() => r(2), 400)),
  ProbeExitNode: () => new Promise((r) => setTimeout(() => r({ ok: true, latencyMs: 41, measuredKbps: 39000, domainsTried: 3, domainsOk: 3, paymentRequired: false }), 600)),
  GetProbeDomains: () => [...probeDomains],
  SetProbeDomains: (d) => { probeDomains = [...d]; return null; },
  // directly the usual suspects are blocked, through the exit everything opens but one
  CheckSites: (exit, sites) => new Promise((r) => setTimeout(() => r(sites.map((s) => {
    const host = s.replace(/^https?:\/\//, '').split('/')[0];
    const target = host.includes(':') ? host : host + ':443';
    const blocked = /youtube|discord|instagram|facebook|x\.com|signal|linkedin|viber|whatsapp|chatgpt/.test(target);
    const ms = 40 + Math.round(Math.random() * 160);
    return {
      host: target,
      direct: blocked ? { ok: false, ms: 0, reason: /youtube/.test(target) ? 'no answer' : 'connection reset (blocked)' } : { ok: true, ms },
      exit: exit === '' ? undefined : /spotify/.test(target) ? { ok: false, ms: 0, reason: 'the exit could not reach it' } : { ok: true, ms: ms + 60 },
    };
  })), 900)),
  GetGroupInvite: () => 'fogroup2:ZGVtby1pbnZpdGUtMGYzYTljMWU',
  GroupInvites: (gid) => (groupInvites[gid] || []).map((i) => ({ ...i, state: i.revoked ? 'revoked' : i.uses && i.used >= i.uses ? 'used' : 'active', canRevoke: !i.revoked })),
  GroupInviteCreate: (gid, spec) => {
    const n = Math.random().toString(16).slice(2).padEnd(32, '0').slice(0, 32);
    const link = 'fogroup2:ZGVtby0' + n;
    const inv = { n, label: spec.label, exp: sec(Date.now()) + spec.hours * 3600, uses: spec.uses, used: 0, role: spec.role, issuer: SELF, mine: true,
      link, webLink: 'https://admiralcore.github.io/echofog/join/#group/' + link.slice(9) };
    (groupInvites[gid] = groupInvites[gid] || []).unshift(inv);
    return { ...inv, state: 'active', canRevoke: true };
  },
  GroupTimeout: (_g, id, min) => { const m = groupMembers.find((x) => x.peerId === id); if (m) m.timeout = min ? sec(Date.now()) + min * 60 : 0; modLog.unshift({ ts: Date.now(), actor: SELF, action: min ? 'timeout' : 'timeoutLifted', target: id, until: m?.timeout || 0 }); return null; },
  GroupModerationLog: () => modLog,
  GroupJoinRequests: () => joinRequests,
  SetOwnProfile: () => null,
  AllowContactFromSpaces: () => false,
  SetAllowContactFromSpaces: () => null,
  AddContactFromSpace: () => null,
  GroupJoinDecide: (_g, id, accept) => {
    const i = joinRequests.findIndex((r) => r.peerId === id);
    if (i < 0) throw new Error('no such request (somebody may have decided already)');
    joinRequests.splice(i, 1);
    if (accept) { groupMembers.push({ peerId: id, role: 'member' }); modLog.unshift({ ts: Date.now(), actor: SELF, action: 'admit', target: id }); }
    return null;
  },
  AccountCopySave: () => 'C:/Users/demo/Documents/echofog-account.fogacc',
  AccountInvites: () => mockInvites,
  AccountInvitesRevoke: () => { const n = mockInvites; mockInvites = 0; return n; },
  AccountCopyPick: () => 'C:/Users/demo/Downloads/echofog-account.fogacc',
  AccountCopyOpen: (_p, pass) => { if (pass !== 'correct horse') throw new Error('not an account copy, or the password is wrong'); return { contacts: 3, rules: 2, profile: true, spaces: 2 }; },
  GroupFileSave: (_g, title) => 'C:/Users/demo/Documents/' + title + '.fogzip',
  GroupFilePick: () => 'C:/Users/demo/Downloads/Old Friends.fogzip',
  // a file saved without a password opens with the field empty; the demo file keeps its password
  GroupFileOpen: (_p, pass) => { if (pass && pass !== 'correct horse') throw new Error('not a group file, or the password is wrong'); return { group: groups[1] || groups[0], events: 42 }; },
  GroupInviteRevoke: (gid, n) => { const i = (groupInvites[gid] || []).find((x) => x.n === n); if (i) i.revoked = true; return null; },
  GetContacts: () => contacts,
  // ?v2: user names. Taken: "alice" and "taken"; "busy" answers that the server is down; "alicia" asks for consent
  NamesState: () => ({ available: V2, ...namesMock.own, weekly: namesMock.weekly }),
  NamesClaim: async (name, findable) => {
    await new Promise((r) => setTimeout(r, 900));
    if (name === 'alice' || name === 'taken') return { status: 'taken' };
    if (name === 'busy') { namesMock.own = { pending: { name, status: 'unavailable' } }; return { status: 'unavailable' }; }
    namesMock.own = { name, findable, renewed: sec(Date.now()), renameFrom: sec(Date.now()) + 30 * 86400 };
    return { status: 'ok' };
  },
  NamesSetFindable: (on) => { namesMock.own.findable = !!on; return { status: 'ok' }; },
  NamesRelease: () => { namesMock.own = {}; return { status: 'ok' }; },
  NamesSearch: (prefix) => ({ status: 'ok', names: ['alice', 'alicia', 'ali_baba'].filter((n) => n.startsWith(prefix)), more: prefix === 'ali' }),
  NamesAdd: (name, consent, newKey) => {
    if (name === 'ali_baba' && !newKey) return { status: 'key-changed', movedVerified: true };
    if (name === 'alicia' && !consent) return { status: 'entry-needs-consent' };
    if (!['alice', 'alicia', 'ali_baba'].includes(name)) return { status: 'not-found' };
    return { status: 'ok', peerId: ALICE };
  },
  NamesOfContact: (id) => (id === ALICE ? { name: 'alice', checked: sec(Date.now()) - 86400, moved: false } : id === BOB ? { name: 'bob', checked: sec(Date.now()), moved: true } : {}),
  NamesCheckContact: (id) => ({ status: 'ok', ...(id === BOB ? { name: 'bob', moved: true } : { name: 'alice', moved: false }), checked: sec(Date.now()) }),
  NamesSetWeekly: (on) => { namesMock.weekly = !!on; return null; },
  GetPrivacy: () => ({ ...privacyMock.privacy }),
  NoticeShowText: () => !!privacyMock.noticeText,
  SetNoticeShowText: (on) => { privacyMock.noticeText = !!on; return null; },
  GetReadReceipts: () => privacyMock.receipts !== false,
  SetReadReceipts: (on) => { privacyMock.receipts = !!on; return null; },
  SetPrivacy: (p) => {
    if (!['everyone', 'contacts'].includes(p.messages) || !['everyone', 'contacts', 'nobody'].includes(p.calls)) throw new Error('messages: everyone or contacts; calls: everyone, contacts or nobody');
    privacyMock.privacy = { messages: p.messages, calls: p.calls };
    return null;
  },
  GetBlockedPeers: () => privacyMock.blocked.map((b) => ({ ...b })),
  BlockPeer: (id) => {
    const alias = contacts.find((c) => c.peer_id === id)?.alias || '';
    privacyMock.blocked = [{ peer_id: id, alias, at: sec(Date.now()) }, ...privacyMock.blocked.filter((b) => b.peer_id !== id)];
    privacyMock.requests = privacyMock.requests.filter((r) => r.peer_id !== id);
    return null;
  },
  UnblockPeer: (id) => { privacyMock.blocked = privacyMock.blocked.filter((b) => b.peer_id !== id); return null; },
  GetMessageRequests: () => privacyMock.requests.map((r) => ({ ...r })),
  AcceptMessageRequest: (id, alias) => {
    const r = privacyMock.requests.find((x) => x.peer_id === id);
    if (!r) throw new Error('no request from this peer');
    contacts.push({ peer_id: id, pub_key: r.pub_key, alias: alias || 'Unknown User', is_online: true });
    privacyMock.requests = privacyMock.requests.filter((x) => x.peer_id !== id);
    return null;
  },
  DismissAllMessageRequests: () => { const n = privacyMock.requests.length; privacyMock.requests = []; return n; },
  DismissMessageRequest: (id) => { privacyMock.requests = privacyMock.requests.filter((x) => x.peer_id !== id); return null; },
  GetChatHistory: (peer) => [...(history[peer] || [])].reverse(),
  SendMessage: (pub, text) => {
    const c = contacts.find((x) => x.pub_key === pub);
    const msg = { id: 'm' + Date.now(), text, timestamp: sec(Date.now()), is_mine: true, sender_id: SELF, target_id: c.peer_id };
    history[c.peer_id] = [...(history[c.peer_id] || []), msg];
    return null;
  },
  // files: see fx above
  ListFileTransfers: (peer) => Object.values(fx).filter((t) => !peer || t.peer === peer).map((t) => ({ ...t })),
  PickAndSendFile: (pub) => new Promise((r) => setTimeout(() => r(offerFile(pub, 'C:/Users/demo/Pictures/holiday-photos.7z')), 300)),
  // a drop: the real core asks in its own dialog and hands back one-time numbers (SEC-WV-1)
  OfferDroppedFiles: (_kind, _id, paths) => (paths || []).map((p) => { const t = 'tk' + Math.random().toString(16).slice(2); dropped[t] = p; return { token: t, name: p.split(/[\/]/).pop(), size: 0 }; }),
  SendPickedFile: (pub, token) => offerFile(pub, takeDropped(token)),
  PickFiles: () => ['park.jpg', 'lake.jpg', 'dog.mp4'].map((n) => { const t = 'tk' + Math.random().toString(16).slice(2); dropped[t] = 'C:/Users/demo/Pictures/' + n; return { token: t, name: n, size: 240000 }; }),
  SendPickedAlbum: (kind, id, ch, th, tokens) => { for (const t of tokens) { if (kind === 'dm') offerFile(id, takeDropped(t)); else postGroupFile(id, takeDropped(t), ch, th); } },
  TransferPicture: () => '',
  PickAndSendGroupFile: (g, ch, th) => new Promise((r) => setTimeout(() => r(postGroupFile(g, 'C:/Users/demo/Documents/roadmap-q4.xlsx', ch, th)), 300)),
  SendPickedGroupFile: (g, ch, th, token) => postGroupFile(g, takeDropped(token), ch, th),
  AcceptFile: (id) => {
    const t = fx[id];
    if (!t || t.state !== 'offered') throw new Error('the transfer is ' + (t ? t.state : 'gone'));
    if (t.size > 600 * MB && !t.warned) { t.warned = true; throw new Error('not enough disk space: 612.0 MiB needed, 410.3 MiB free (try again: the preview frees some)'); }
    Object.assign(t, { state: 'active', path: 'C:/Users/demo/Downloads/EchoFog/' + t.name });
    pushFx(t);
    runFx(t);
    return { ...t };
  },
  DeclineFile: (id) => { Object.assign(fx[id], { state: 'declined' }); pushFx(fx[id]); return null; },
  CancelFile: (id) => { Object.assign(fx[id], { state: 'cancelled', rate: 0 }); pushFx(fx[id]); return null; },
  IsRiskyFile: (name) => RISKY.test(name),
  OpenTransferFile: (id, allowRisky) => { if (RISKY.test(fx[id].name) && !allowRisky) throw new Error('this file runs a program when opened'); console.info('[mock] open', fx[id].path); return null; },
  ShowTransferFile: (id) => { console.info('[mock] show in folder', fx[id].path); return null; },
  GetDownloadDir: () => 'C:/Users/demo/Downloads/EchoFog',
  ...storageMock,
  // the pixel wall of a space (MSG-FUN-2): a small wall with a few pixels, one pixel a minute
  PixelWall: () => {
    const cells = new Uint8Array(wallMock.side * wallMock.side).fill(255);
    for (const f of wallMock.frames) cells[f.y * wallMock.side + f.x] = f.c;
    let bin = '';
    for (const v of cells) bin += String.fromCharCode(v);
    // the last pixels of the account (peer "me") are not confirmed yet in the demo
    const pendCells = new Uint8Array(cells.length);
    let mine = 0;
    for (const f of wallMock.frames) if (f.a === 'me') { pendCells[f.y * wallMock.side + f.x] = 1; mine++; }
    let pend = '';
    for (const v of pendCells) pend += String.fromCharCode(v);
    return { configured: true, enabled: true, width: wallMock.side, height: wallMock.side, intervalSecs: 60, cells: btoa(bin),
      counted: wallMock.frames.length, nextAt: wallMock.nextAt > Date.now() ? wallMock.nextAt : 0, canPlace: true, canSetup: true, canClear: true, closed: false,
      pending: btoa(pend), unconfirmed: mine, maxUnconfirmed: 16, needsModerator: false };
  },
  PixelPlace: (_g, x, y, c) => {
    if (wallMock.nextAt > Date.now()) throw new Error('The next pixel can be placed a little later');
    wallMock.frames.push({ x, y, c, a: 'me', t: Date.now() });
    wallMock.nextAt = Date.now() + 60000;
    return null;
  },
  PixelSetup: () => null,
  PixelClear: (_g, node) => { wallMock.frames = wallMock.frames.filter((f) => f.a !== node); return null; },
  PixelHistory: (_g, from, limit) => ({ frames: wallMock.frames.slice(from, from + limit), total: wallMock.frames.length }),
  PixelExport: (_g, title) => { console.info('[mock] save wall', title); return 'C:/Users/demo/Pictures/' + title + '.png'; },
  // saved messages
  ListSavedMessages: () => [...savedMock].sort((a, b) => b.savedAt - a.savedAt),
  SaveMessage: (m) => {
    const s = { ...m, id: m.chatId + '/' + m.msgId, savedAt: Date.now() };
    const i = savedMock.findIndex((x) => x.id === s.id);
    if (i >= 0) savedMock.splice(i, 1);
    savedMock.push(s);
    return s;
  },
  UnsaveMessage: (id) => { const i = savedMock.findIndex((x) => x.id === id); if (i >= 0) savedMock.splice(i, 1); return null; },
  // the preview has no save dialog: the browser downloads the text
  SaveTextFile: (name, text) => {
    const a = document.createElement('a');
    a.href = URL.createObjectURL(new Blob([text], { type: 'text/plain' }));
    a.download = name;
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
    return name;
  },
  GetPeerBalance: () => 0,
  ListGroups: () => groups,
  CreateGroup: (title, _d, kind) => { const g = { id: 'grp_' + Date.now(), title, kind, members: 1, myRole: 'owner', readOnly: kind === 'channel', description: '' }; groups.push(g); return g; },
  JoinGroup: (invite) => { if (!invite.startsWith('fogroup1:')) throw new Error('this is not a group invite'); return groups[0]; },
  GetGroupMessages: () => groupMsgs,
  SendGroupMessage: (id, text) => {
    const m = { id: 'g' + Date.now(), sender: SELF, text, timestamp: Date.now(), isMine: true, delivered: 4, failed: 0 };
    groupMsgs.push(m);
    return m;
  },
  ListGroupMembers: (gid) => {
    const defs = groupRoles[gid] || {};
    const rankOf = (r) => RANKS[r] || defs[r]?.rank || 0;
    const me = rankOf(groupMembers.find((m) => m.peerId === SELF)?.role);
    const assignable = ['admin', ...Object.keys(defs), 'moderator', 'member', 'restricted'].sort((a, b) => rankOf(b) - rankOf(a));
    return groupMembers.map((m) => {
      const isMe = m.peerId === SELF;
      const over = !isMe && rankOf(m.role) < 100 && me > rankOf(m.role);
      const roles = over && me >= RANKS.admin ? assignable.filter((r) => rankOf(r) < me || r === m.role) : undefined;
      return { ...m, roleTitle: defs[m.role]?.title || '', roleColor: defs[m.role]?.color || 0, isMe, online: isMe || m.peerId.charCodeAt(0) % 2 === 0,
        canKick: over && me >= RANKS.moderator, canBan: over && me >= RANKS.admin, roles, canTransfer: !isMe && me >= 100,
        canTimeout: over && me >= RANKS.moderator, timeout: m.timeout && m.timeout > sec(Date.now()) ? m.timeout : 0 };
    });
  },
  GroupRoles: (gid) => {
    const defs = groupRoles[gid] || {};
    const me = RANKS[groups.find((x) => x.id === gid)?.myRole] || 0;
    const count = (id) => groupMembers.filter((m) => m.role === id).length;
    const list = [...BUILTIN_ROLES.map((r) => ({ ...r, title: '', color: 0, ...(defs[r.id] || {}), builtin: true })),
      ...Object.values(defs).filter((r) => !RANKS[r.id]).map((r) => ({ ...r, builtin: false }))];
    return list.sort((a, b) => b.rank - a.rank).map((r) => ({ ...r, members: count(r.id), canEdit: me >= RANKS.admin && r.rank < 100 && (me >= 100 || r.rank < me), canRemove: !r.builtin && me >= RANKS.admin }));
  },
  GroupRoleSave: (gid, r) => {
    const defs = (groupRoles[gid] = groupRoles[gid] || {});
    const id = r.id || 'r-' + Date.now().toString(16).slice(-8);
    if (!r.builtin && (r.rank < 1 || r.rank >= 100)) throw new Error('you may change only roles below your own, granting only what you may do yourself');
    defs[id] = { id, title: r.title, color: r.color, rank: RANKS[id] || r.rank, perms: r.perms };
    return { ...r, id };
  },
  GroupRoleRemove: (gid, id) => {
    delete (groupRoles[gid] || {})[id];
    groupMembers.forEach((m) => { if (m.role === id) m.role = 'member'; });
    return null;
  },
  ChatMainChannel: (ref) => ({ ...(mainChans[ref.id] || {}), canSend: true }),
  ChatMainChannelSave: (ref, spec) => { mainChans[ref.id] = { ...(mainChans[ref.id] || {}), name: spec.name, topic: spec.topic, readOnly: spec.readOnly, slowSecs: spec.slowSecs, open: spec.open, overrides: spec.overrides || [] }; return null; },
  ChatChannelPlace: (ref, id, parent) => {
    if (id === '') { mainChans[ref.id] = { ...(mainChans[ref.id] || {}), parent }; return null; }
    const ch = (spaceChans[ref.id] || []).find((x) => x.id === id);
    if (ch) ch.parent = parent;
    return null;
  },
  ChatCategoriesSetup: (ref, textName, voiceName) => {
    const list = (spaceChans[ref.id] = spaceChans[ref.id] || []);
    if (list.some((x) => x.category)) throw new Error('the space has categories already');
    const ids = ['cat-text-' + Date.now().toString(36), 'cat-voice-' + Date.now().toString(36)];
    list.forEach((x) => { x.parent = x.voice ? ids[1] : ids[0]; });
    list.push({ id: ids[0], name: textName, category: true, position: 0 }, { id: ids[1], name: voiceName, category: true, position: 1 });
    mainChans[ref.id] = { ...(mainChans[ref.id] || {}), parent: ids[0] };
    return ids;
  },
  SetGroupRole: (_g, id, role) => { const m = groupMembers.find((x) => x.peerId === id); if (!m) throw new Error('this person is not in the group'); m.role = role; return null; },
  RemoveGroupMember: (_g, id) => { const i = groupMembers.findIndex((x) => x.peerId === id); if (i < 0) throw new Error('this person is not in the group'); groupMembers.splice(i, 1); return null; },
  UnbanGroupMember: async () => {},
  GroupBans: async () => [],
  ForgetGroup: async () => {},
  RetryPendingJoins: async () => 0,
  AddGroupMember: (_g, key) => { if (!/^[0-9a-f]{64}$/i.test(key)) throw new Error('member key must be 32 bytes of hex'); groupMembers.push({ peerId: hex(40 + groupMembers.length), role: 'member' }); return null; },
  LeaveGroup: () => null,
  TransferGroupOwnership: (_g, id) => { groupMembers.forEach((m) => { if (m.role === 'owner') m.role = 'admin'; }); const t = groupMembers.find((x) => x.peerId === id); t.role = 'owner'; groups[0].myRole = 'admin'; return null; },
  DeleteGroup: (_id, pass) => { if (pass !== 'demo1234') throw new Error('wrong app password'); groups.length = 0; return null; },
  ChatGroupPhoto: () => null,
  SaveSpaceMeta: (id, title, description) => { const g = groups.find((x) => x.id === id); if (g) Object.assign(g, { title, description }); return null; },
  ChatSounds: () => [],
  ChatSoundSet: () => null,
  GroupInviteContacts: (_g, ids) => ids.length,
  InspectGroupInvite: () => ({ groupId: 'gx', title: 'Design crew', kind: 'group', members: 4, approval: true, exp: Math.floor(Date.now() / 1000) + 6 * 86400 }),
  EndGroupCall: () => null,
  StartGroupCall: () => ({ callId: 'call_group_demo', coordinator: SELF, from: SELF, startedAt: Math.floor(Date.now() / 1000) }),
  ActiveGroupCall: () => null,
  KeepGroupCallAlive: () => null,
  InviteToCall: () => ({ callId: 'call_demo', coordinator: SELF }),
  GetStreamQualities: () => qualities,
  GetAnonymity: () => ({ mode: anonMock.mode, walletDirect: anonMock.wallet, running: anonMock.running, seenBy: anonMock.running === 'tor' ? 'nobody' : anonMock.running === 'relay' ? 'relay' : 'network', hasProxy: true, hasRelay: true, restart: anonMock.mode !== anonMock.running }),
  SetAnonymity: (mode, wallet) => { anonMock.mode = mode; anonMock.wallet = wallet; return null; },
  // nearby contacts (preview only): locked while anonymous mode is saved; Bob is on the network when it is on
  GetLANDiscovery: () => {
    const locked = anonMock.mode !== '';
    const off = lanMock.mode === 'off' || (lanMock.mode === 'auto' && !lanMock.own);
    return { mode: lanMock.mode, state: locked ? 'locked' : off ? 'off' : 'on', locked: locked ? 'anonymous' : '', network: lanMock.own ? 'own' : 'other', nearby: locked || off ? [] : [BOB], outside: new URLSearchParams(location.search).has('offline') ? 0 : 2 };
  },
  SetLANDiscovery: (mode) => { if (!['auto', 'on', 'off'].includes(mode)) throw new Error('mode'); lanMock.mode = mode; return null; },
  SetLANNetwork: (own) => { lanMock.own = !!own; return null; },
  CallStreamStats: () => { const s = Date.now() / 1000; return { own: false, unitsSent: Math.floor(s * 1100), delivered: Math.floor(s * 1050), lost: Math.floor(s / 3), nacked: Math.floor(s * 2), retransmitted: 0, sendKbps: 11800, videoSent: Math.floor(s * 1100), videoDropped: Math.floor(s / 7), videoFailed: 0, keyframesServed: 4, netDroppedOut: 0, netDroppedIn: Math.floor(s / 5) }; },
  // going back in a stream and clips (preview only: a 45 s window, 20 s behind)
  StreamRewindStatus: () => ({ supported: true, windowSeconds: 45, behindSeconds: rewindMock.behind, rewound: rewindMock.behind > 0, short: false, clipsAllowed: true, enabled: true, budgetMB: 256 }),
  RewindStreamBack: (_id, back) => { rewindMock.behind = Math.min(45, back); return { supported: true, windowSeconds: 45, behindSeconds: rewindMock.behind, rewound: true, short: back > 45, clipsAllowed: true, enabled: true, budgetMB: 256 }; },
  ReturnStreamLive: () => { rewindMock.behind = 0; return null; },
  ExportStreamClip: (_id, seconds) => ({ path: 'mock-clip.mp4', seconds, bytes: 3 * 1024 * 1024, droppedFrames: 0 }),
  ClipChunk: () => ({ data: '', size: 0 }),
  DiscardClip: () => null,
  SendClipToChat: () => null,
  // the photo booth of a call (preview only: the room allows it, the picture is not kept)
  BoothSnap: () => null,
  BoothSavePNG: () => 'mock-booth.png',
  ExportBooth: () => 'mock-export.png',
  SendBoothToChat: () => null,
  DiscardBooth: () => null,
  SetUploadCapacity: () => null,
  SetCallBackdrop: (name) => { backdrops[SELF] = name; if (call.members.length) emit('call:roster', roster()); return null; },
  JoinRoom: () => joinRoom(),
  CallTag: (id) => (id ? '0badcafe' : ''),
  SubmitCallAnswer: (sdp) => submitAnswer(sdp),
  GetCallRoster: () => roster(),
  GetCallSlots: () => Object.entries(call.slots).map(([slot, v]) => ({ slot, ...v, active: true })),
  WatchStream: (id) => watch(id),
  UnwatchStream: (id) => unwatch(id),
  StartStream: (id, type, q) => {
    if (q === '2160p60') throw new Error('4K 60 fps needs 25000 kbps, available 20000 kbps');
    const qq = qualities.find((x) => x.id === q) || qualities[3];
    // like the core: our own stream is announced to our UI too
    emit('call:stream_announced', { streamId: id, broadcaster: SELF, mediaType: type, bitrate: qq.bitrateKbps, width: qq.width, height: qq.height, fps: qq.fps, codec: 'h264', qualityId: qq.id });
    return null;
  },
  StopScreenShare: (id) => { emit('call:stream_closed', { streamId: id }); return null; },
  NativeScreenAvailable: () => ({ available: !new URLSearchParams(location.search).has('nonative'), reason: 'no hardware H.264 encoder' }),
  ListScreenSources: () => screenSources,
  StartNativeScreen: (id, src) => {
    if (src === 'window:103') throw new Error('capture: CreateForWindow: E_ACCESSDENIED');
    nativeMock = { id, at: Date.now() };
    return null;
  },
  UpdateNativeScreen: () => null,
  StopNativeScreen: () => { nativeMock = null; return null; },
  StartNativeScreenAudio: () => null,
  StopNativeScreenAudio: () => null,
  // a thumbnail per source: its name on a color of its own
  GetScreenPreviews: (ids) => Object.fromEntries((ids || []).map((id, i) => [id, mockThumb(id, i)])),
  NativeScreenStats: () => nativeStats(),
  UpdateStreamQuality: () => null,
  SetVADState: () => null,
  SetMicMuted: () => null,
  SetWhisperLine: () => null, StartWhisper: () => null, StopWhisper: () => null, WhisperActive: () => false, WhisperAvailable: () => true, SetWhisperReceiveState: () => null,
  LeaveRoom: () => leave(),
  ReportCallMember: (peer) => {
    setTimeout(() => {
      call.members = call.members.filter((p) => p !== peer);
      emit('call:roster', roster());
    }, 1500);
    return null;
  },
  RequestRelayChange: () => null,
  // ?path=cgnat|router|remote|trying|checking|anonymous|proxy|settings|guard|ping|capped|direct: why the
  // call goes through a relay (the badge on the call stage); &pair: a call of two instead of a group
  GetCallPath: () => callPath(),
  GetCallRelays: () => new Promise((r) => setTimeout(() => r(callRelays()), 700)),
  SwitchCallRelay: (via) => new Promise((resolve, reject) => setTimeout(() => {
    const list = callRelays().filter((x) => x.connected);
    const next = via ? list.find((x) => x.peerId === via) : list.find((x) => x.peerId !== pathMock.relay);
    if (!next) return reject(new Error('no other relay could reach the peer: both sides must be connected to a relay for it to carry a call'));
    pathMock.relay = next.peerId;
    resolve(null);
  }, 800)),
  // ?testnet: the wallet is on the TON testnet, to see the test-coins notice on the money screens
  GetTonWallet: () => ({ address: 'UQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAJKZ', rawAddress: '0:0000…', network: new URLSearchParams(location.search).has('testnet') ? 'testnet' : 'mainnet', topUpLink: 'ton://transfer/UQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAJKZ', frozen: false }),
  // ?nofunds: an empty wallet and vault (with funds the hidden wallet keeps its item in Settings > Advanced)
  GetTonBalance: () => (new URLSearchParams(location.search).has('nofunds')
    ? { nano: '0', ton: '0', deployed: true, usdRate: 5.42, usdtAvailable: true, usdt: '0' }
    : { nano: '2483100000', ton: '2.4831', deployed: true, usdRate: 5.42, usdtAvailable: true, usdt: '25.5' }),
  GetTonHistory: () => [
    { hash: 'a1', time: sec(now - 40 * min), incoming: false, ton: '0.05', counterparty: 'UQCx1nodeOperatorAddressExample000000000000000', comment: 'echofog: 4.8 GB via node 7f3a', feeTon: '0.004', failed: false },
    { hash: 'a2', time: sec(now - 3 * 60 * min), incoming: false, ton: '0.02', counterparty: 'UQDy2anotherNodeAddressExample0000000000000000', comment: 'echofog: 1.9 GB via node c41e', feeTon: '0.004', failed: false },
    { asset: 'USDT', hash: 'a4', time: sec(now - 5 * 60 * min), incoming: true, ton: '25.5', counterparty: 'UQFriendAddressExample0000000000000000000000000', comment: 'for the proxy', feeTon: '0', failed: false },
    { hash: 'a3', time: sec(now - 26 * 60 * min), incoming: true, ton: '2.5', counterparty: 'EQTelegramWalletHotAddressExample00000000000000', comment: '', feeTon: '0', failed: false },
  ],
  SendTon: () => new Promise((r) => setTimeout(() => r('9f2c4e…mock'), 900)),
  SendUsdt: () => new Promise((r) => setTimeout(() => r('7a1b…mock'), 900)),
  ExportTonRecoveryPhrase: (pw) => { if (pw !== 'mock-test-pass') throw new Error('wrong password'); return 'abandon ability able about above absent absorb abstract absurd abuse access accident account accuse achieve acid acoustic acquire across act action actor actress actual'.split(' '); },
  SetPayAsset: (a) => { payMock.payAsset = a; return null; },
  GetExitPayment: () => ({ ...payMock }),
  SetAutoPay: (on, chunk, cap) => { if (!(Number(chunk) >= 0.01)) throw new Error('enter the top-up amount in USDT, for example 1'); Object.assign(payMock, { autoPay: on, chunkUsdt: String(chunk), dailyCapUsdt: String(cap) }); return null; },
  PayExit: (amt) => new Promise((r) => setTimeout(() => { Object.assign(payMock, { needsPayment: false, pending: true, remainingGb: 20, spentTodayUsdt: String(Number(payMock.spentTodayUsdt) + Number(amt)) }); r('beef...mock'); }, 800)),
  GetVPNStatus: () => ({ ...vpnMock, blocked: vpnMock.wholeComputer && !(vpnMock.running && vpnMock.tunnelReady) }),
  GetVPNHistory: () => {
    const live = vpnMock.running ? [{ peerId: vpnMock.relayPeerId, addr: '203.0.113.7:443', startedAt: sec(Date.now()) - 600, updatedAt: sec(Date.now()), readyMs: 820, bytesRx: vpnMock.bytesRx || 48e6, bytesTx: vpnMock.bytesTx || 3e6, refused: 788, refusedBy: { 'dial failed': 786, 'timed out': 2 }, remaining: 20.7e9, remainingAt: sec(Date.now()), lastState: vpnMock.exitState, pricePerMb: 49, active: true }] : [];
    return [...live, ...historyMock];
  },
  ClearVPNHistory: () => { historyMock.length = 0; return null; },
  GetSavedExits: () => {
    const all = [...impl.GetVPNHistory()];
    const by = new Map();
    for (const s of all) {
      let e = by.get(s.peerId);
      if (!e) { e = { peerId: s.peerId, addr: s.addr, sessions: 0, bytesRx: 0, bytesTx: 0, refused: 0, lastUsed: s.startedAt, lastReadyMs: s.readyMs, lastState: s.lastState, pricePerMb: s.pricePerMb, priceKnown: true, active: false, ...(exitLabels[s.peerId] || {}) }; by.set(s.peerId, e); }
      Object.assign(e, exitGeo[s.peerId] || {});
      if ((s.remainingAt || 0) > (e.remainingAt || 0)) { e.remaining = s.remaining; e.remainingAt = s.remainingAt; }
      for (const [k, v] of Object.entries(s.refusedBy || {})) { e.refusedBy = e.refusedBy || {}; e.refusedBy[k] = (e.refusedBy[k] || 0) + v; }
      e.sessions++; e.bytesRx += s.bytesRx; e.bytesTx += s.bytesTx; e.refused += s.refused; e.active = e.active || !!s.active;
    }
    return [...by.values()].sort((a, b) => (b.favorite ? 1 : 0) - (a.favorite ? 1 : 0) || b.lastUsed - a.lastUsed);
  },
  SetExitName: (id, name) => { exitLabels[id] = { ...(exitLabels[id] || {}), name: name.trim().slice(0, 40) }; return null; },
  SetExitFavorite: (id, on) => { exitLabels[id] = { ...(exitLabels[id] || {}), favorite: on }; return null; },
  ForgetExit: (id) => { for (let i = historyMock.length - 1; i >= 0; i--) if (historyMock[i].peerId === id) historyMock.splice(i, 1); delete exitLabels[id]; return null; },
  ConnectLastExit: () => new Promise((r, j) => setTimeout(() => {
    if (!historyMock.length) return j(new Error('no exit used yet'));
    Object.assign(vpnMock, { running: true, listenAddr: '127.0.0.1:1080', tunnelReady: true, tunnelNotice: '', exitState: 'ok', relayPeerId: historyMock[0].peerId });
    emit('vpn:started', {});
    r(null);
  }, 700)),
  StartVPN: () => {
    const state = exitMock === 'switch' ? 'ok' : exitMock;
    Object.assign(vpnMock, { running: true, listenAddr: '127.0.0.1:1080', tunnelReady: state === 'ok', tunnelNotice: '', exitState: state, relayPeerId: hex(9) },
      state === 'ok' ? {} : { refused: 7, lastRefusalReason: state === 'quota' ? 'payment' : 'denied', lastRefusalHost: 'youtube.com:443', lastRefusalAt: sec(now) },
      exitMock === 'switch' ? { switches: 1, lastSwitch: { from: hex(8), to: hex(9), reason: 'failing', at: sec(Date.now()) } } : {});
    emit('vpn:started', {});
    return null;
  },
  SetVPNAutoSwitch: (on) => { vpnMock.autoSwitch = on; return null; },
  StopVPN: () => { Object.assign(vpnMock, { running: false, wholeComputer: false, tunnelReady: false }); emit('vpn:stopped', {}); return null; },
  // UI-HIDE-1: the VPN and the wallet are hidden; ?vpn and ?wallet show them (as ECHOFOG_FEATURES does)
  featuresMock: { vpn: new URLSearchParams(location.search).has('vpn'), wallet: new URLSearchParams(location.search).has('wallet') },
  GetFeatures() { return this.featuresMock; },
  SetFeatures(f) { this.featuresMock = { vpn: !!f.vpn, wallet: !!f.wallet }; },
  // ?held: the kill switch holds the traffic after a crash (shown before login too)
  killHeld: new URLSearchParams(location.search).has('held'),
  KillSwitchHeld() { return this.killHeld; },
  ReleaseKillSwitch() { this.killHeld = false; },
  SetKillSwitch: (on) => { vpnMock.killSwitch = on; },
  StopVPNForSwitch: () => {
    Object.assign(vpnMock, { running: false, tunnelReady: false, wholeComputer: vpnMock.killSwitch && vpnMock.wholeComputer });
    emit('vpn:stopped', {});
    return null;
  },
  SetWindowOpen: () => Promise.resolve(),
  SetWholeComputer: (on) => new Promise((r) => setTimeout(() => { vpnMock.wholeComputer = on; r(null); }, on ? 1500 : 300)),
  ListExitNodes: () => (MARKET ? marketExits : [
    { peerId: hex(9), pricePerMb: 49, claimedKbps: 50000, measuredKbps: 41000, latencyMs: 38, domainsOk: 3, domainsTried: 3, freeTestKb: 512, probes: 4, successes: 4, score: 0.86, connected: true },
    { peerId: hex(10), pricePerMb: 0, claimedKbps: 20000, measuredKbps: 0, latencyMs: 112, domainsOk: 0, domainsTried: 0, freeTestKb: 0, probes: 0, successes: 0, score: 0.4, connected: false },
  ]),
  GetSupport: () => ({ ...supportMock }),
  SetSupportPercent: (p) => { if (p < 0 || p > 20) throw new Error('support share must be between 0 and 20 percent'); supportMock.percent = p; return null; },
  GetOnRampURL: () => 'https://example.invalid/buy?address=UQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAJKZ',
  PayForTraffic: () => new Promise((r) => setTimeout(() => r('c0ffee…mock'), 900)),
  // the TON deposit for paid nodes: ?vault=none (no deposit yet), ?vault=closing, ?vault=ready (withdrawal can finish)
  GetVault: () => ({ ...vaultMock, ...(new URLSearchParams(location.search).has('nofunds') ? { depositTon: '0' } : {}), canFinish: vaultMock.closing && Date.now() / 1000 >= vaultMock.withdrawAt }),
  VaultDeposit: (a) => new Promise((r, j) => setTimeout(() => {
    const n = Number(a);
    if (!(n > 0)) return j(new Error('enter an amount in TON'));
    if (!vaultMock.deployed && n < Number(vaultMock.minFirstTon)) return j(new Error(`the first deposit must be at least ${vaultMock.minFirstTon} TON`));
    Object.assign(vaultMock, { deployed: true, depositTon: String(+(Number(vaultMock.depositTon) + n - (vaultMock.deployed ? 0 : 0.008)).toFixed(4)) });
    r('d3p0…mock');
  }, 900)),
  VaultRequestWithdraw: () => new Promise((r) => setTimeout(() => { Object.assign(vaultMock, { closing: true, withdrawAt: sec(Date.now()) + 24 * 3600 }); r('w1…mock'); }, 700)),
  VaultCancelWithdraw: () => new Promise((r) => setTimeout(() => { Object.assign(vaultMock, { closing: false, withdrawAt: 0 }); r('c4…mock'); }, 700)),
  VaultExecuteWithdraw: () => new Promise((r, j) => setTimeout(() => {
    if (Date.now() / 1000 < vaultMock.withdrawAt) return j(new Error('the 24 hours are not over yet'));
    Object.assign(vaultMock, { closing: false, withdrawAt: 0, depositTon: '0' });
    r('e5…mock');
  }, 700)),
  GetVoucherEarnings: () => V2 ? { owedTon: '0', cashedTon: '0', quoteNano: 0, claimProblem: '', walletAddr: '' } : ({ owedTon: '0.7412', cashedTon: '1.2875', quoteNano: 9800000, claimProblem: 'the node wallet has no TON to pay the fee for cashing vouchers', walletAddr: 'UQBmockWalletAddressForGas0000000000000000000000' }),
  GetTonTopUpLink: (a) => 'ton://transfer/UQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAJKZ' + (a ? `?amount=${Math.round(Number(a) * 1e9)}` : ''),
};

const groupMembers = [SELF, ALICE, BOB, CAROL, DAVE].map((p) => ({ peerId: p, role: p === SELF ? 'owner' : p === ALICE ? 'admin' : p === CAROL ? 'helper' : 'member' }));
const groups = [{ id: 'grp_launch', title: 'EchoFog Launch', kind: 'group', members: 5, myRole: 'owner', readOnly: false, description: 'Release room' }];
let probeDomains = ['www.google.com:443', 'www.wikipedia.org:443'];
const settingsMock = { directSocket: false, socketBufferMb: 8 };
let wrappedHiddenMock = false;
let achieveHiddenMock = false;
const achieveMock = [
  { id: 'messages-1000', kind: 'personal', progress: 1000, goal: 1000, unlocked: true },
  { id: 'midnight-50', kind: 'personal', progress: 38, goal: 50, unlocked: false },
  { id: 'combo-master', kind: 'personal', progress: 1, goal: 1, unlocked: true, at: Date.now() - 86400000 },
  { id: 'year-together', kind: 'shared', progress: 365, goal: 365, unlocked: true, at: Date.now() - 3600000 },
  { id: 'first-call', kind: 'shared', progress: 0, goal: 1, unlocked: false },
  { id: 'circle-10', kind: 'shared', progress: 7, goal: 10, unlocked: false },
];
const HEX64 = /^[0-9a-f]{64}$/;
const relayMock = {
  settings: { server: true, private: false, signalingOnly: false, allowedPeers: [], relays: ['relay.example.org:4001/' + hex(12)], listenPort: 0 },
  chosen: false,
  startPort: 0,
  connectedAt: {},
};
const relayStatus = () => {
  const s = relayMock.settings;
  const q = new URLSearchParams(location.search);
  const natCode = q.has('cgnat') ? 'cgnat' : q.has('symmetric') ? 'symmetric' : q.has('nat') ? 'nomap' : '';
  const addr = natCode ? '' : `203.0.113.7:${s.listenPort || 51234}/${SELF}`;
  return {
    settings: { ...s, allowedPeers: [...s.allowedPeers], relays: [...s.relays] },
    chosen: relayMock.chosen,
    link: addr ? 'echofog://relay/' + addr : '',
    webLink: addr ? 'https://admiralcore.github.io/echofog/join/#relay/' + addr : '',
    addr,
    nat: natCode === 'symmetric' ? 'symmetric' : 'cone',
    mapped: !natCode,
    code: natCode,
    reason: natCode ? 'This computer cannot be reached from the Internet.' : '',
    restartNeeded: s.listenPort !== relayMock.startPort,
    activeCircuits: s.server && !s.signalingOnly ? 2 : 0,
    bytesRouted: s.server ? 18350000 : 0,
    forwarded: s.server ? 42 : 0,
    accessRefused: s.private ? 3 : 0,
    using: s.relays.map((r) => {
      const i = r.lastIndexOf('/');
      const id = r.slice(i + 1);
      return { addr: r.slice(0, i), peerId: id, connected: Date.now() > (relayMock.connectedAt[id] || 0) };
    }),
  };
};
// how the call reaches the others (GetCallPath): Alice and Carol through a relay, Bob directly,
// Dave through the others; the relays carry the price their advert asks (micro-USDT per MB)
const PAIR = new URLSearchParams(location.search).has('pair');
const pathMock = { relay: hex(12), scenario: new URLSearchParams(location.search).get('path') || 'cgnat' };
// in the console: __path('router') shows another case without reloading
window.__path = (scenario) => (pathMock.scenario = scenario);
const CALL_RELAYS = [
  { peerId: hex(12), addr: 'relay.example.org:4001', pingMs: 41, mine: true, guard: false },
  { peerId: hex(13), addr: '203.0.113.24:443', pingMs: 66, mine: false, guard: true },
  { peerId: hex(14), addr: '198.51.100.9:4001', pingMs: 128, mine: false, guard: false },
];
function callRelays() {
  const known = new Set(CALL_RELAYS.map((r) => r.peerId));
  const added = relayMock.settings.relays.map((x) => ({ addr: x.slice(0, x.lastIndexOf('/')), peerId: x.slice(x.lastIndexOf('/') + 1) }))
    .filter((x) => !known.has(x.peerId) && Date.now() > (relayMock.connectedAt[x.peerId] || 0))
    .map((x) => ({ ...x, pingMs: 57, mine: true, guard: false }));
  const carrying = pathMock.scenario === 'direct' ? 0 : PAIR ? 1 : 2;
  return [...CALL_RELAYS, ...added].map((r) => ({ ...r, connected: true, pricePerMb: 0, carrying: r.peerId === pathMock.relay ? carrying : 0 }))
    .concat([{ peerId: hex(15), addr: '', connected: false, pingMs: 0, pricePerMb: 290, mine: false, guard: false, carrying: 0 },
      { peerId: hex(16), addr: '', connected: false, pingMs: 0, pricePerMb: 880, mine: false, guard: false, carrying: 0 }]);
}
function callPath() {
  if (!call.members.length) return { inCall: false, members: [] };
  const PATH = pathMock.scenario;
  const relay = callRelays().find((r) => r.peerId === pathMock.relay) || CALL_RELAYS[0];
  const slow = PATH === 'ping' ? 290 : 0;
  const reason = { ping: 'cgnat', capped: 'cgnat', direct: '' }[PATH] ?? PATH;
  const links = { [ALICE]: 'relay', [BOB]: 'direct', [CAROL]: 'relay', [DAVE]: 'none' };
  const theirs = { [ALICE]: 'symmetric', [BOB]: 'open', [CAROL]: 'cone', [DAVE]: '' };
  const members = call.members.filter((p) => p !== SELF).map((p, i) => {
    const link = PATH === 'direct' && links[p] === 'relay' ? 'direct' : links[p];
    const pingMs = link === 'relay' ? slow + relay.pingMs + 7 + i * 4 : 0;
    return { peer: p, link, relay: link === 'relay' ? relay.peerId : '', relayAddr: link === 'relay' ? relay.addr : '', pingMs, reason: link === 'relay' ? reason : '', theirNat: theirs[p] };
  });
  const relayed = members.filter((m) => m.link === 'relay');
  const pingMs = Math.max(0, ...relayed.map((m) => m.pingMs));
  const nat = { remote: 'public', router: 'cone', checking: 'unknown' }[PATH] || 'symmetric';
  const capped = PATH === 'capped' && relayed.length;
  return {
    inCall: true, members, relayed: relayed.length, reason: relayed.length ? reason : '', pingMs,
    hurts: !relayed.length ? '' : pingMs >= 250 ? 'ping' : capped ? 'capped' : '',
    route: ['anonymous', 'settings', 'proxy'].includes(PATH) ? 'relay' : 'auto',
    nat, mapped: false, carrierNat: ['cgnat', 'ping', 'capped'].includes(PATH), listenPort: PATH === 'router' ? 41641 : 0,
    sendKbps: capped ? 3100 : 0, presetKbps: capped ? 8000 : 0,
  };
}
// ?hidden=1 starts the mock as a hidden node with somebody already joined
const randomSecret = () => btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(16)))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
const accessMock = {
  mode: new URLSearchParams(location.search).has('hidden') ? 'hidden' : 'public',
  nextMode: '',
  secret: randomSecret(),
  secretFromConfig: false,
  network: 'echofog',
  joined: [{ peerId: ALICE, joinedAt: sec(Date.now()) - 86400 * 3, connected: true }, { peerId: hex(31), joinedAt: sec(Date.now()) - 3600, connected: false }],
};
const accessLink = () => {
  const s = accessMock.mode === 'public' ? '' : '&s=' + accessMock.secret;
  const r = accessMock.mode === 'public' ? '' : '&r=' + encodeURIComponent('relay.example.org:4001/' + hex(12));
  return `echofog://join?v=1&net=echofog&p=101&id=${SELF}${s}&a=${encodeURIComponent('203.0.113.7:51234')}${r}`;
};
const sharingMock = { enabled: V2 && new URLSearchParams(location.search).has('access'), config: { pricePerMb: 49, freeTestKb: 512, uploadKbps: 0, freePeers: [BOB] }, lastPublish: 0, expiresAt: 0, lastError: '', accepted: 12, refused: 1, bytes: 734003200, paymentsReady: true, payAddress: '', earnedUsdt: '0.84' };
// protocol 2: the exit is free; who may use it (T10.9): the link, who is connected, who waits for a decision
if (V2) {
  sharingMock.config = { ...sharingMock.config, pricePerMb: 0, freeTestKb: 0 };
  sharingMock.paymentsReady = false;
  sharingMock.access = {
    link: 'echofog://join?v=2&card=Zm9yIHRoZSBwcmV2aWV3IG9ubHk',
    clients: [{ id: hex(21), label: 'Alice', byLink: false, streams: 4 }, { id: hex(22), label: '', byLink: true, streams: 1 }],
    waiting: [{ id: hex(23), tries: 3, last: sec(Date.now()) - 240 }],
    confirmed: [{ id: hex(21), label: 'Alice' }],
    anyUntil: 0,
  };
}
const supportMock = { available: true, percent: 5, pendingTon: '0', pendingUsdt: '0.35', address: 'UQ-project-mock' };
const payMock = { active: true, canPay: true, pricePerGb: '0.05', remainingGb: 0.2, needsPayment: true, autoPay: false, chunkUsdt: '1', chunkGb: 20, dailyCapUsdt: '5', spentTodayUsdt: '0', payAsset: 'auto', takesTon: true, chunkTon: '0.311', pending: false, note: '', lastError: '', paysByVault: true };
// ?exit=disabled|quota|unreachable: the exit refuses to serve us after connecting; ?exit=switch: it
// was just replaced by another one
const exitMock = new URLSearchParams(location.search).get('exit') || 'ok';
const vaultStage = new URLSearchParams(location.search).get('vault');
const vaultMock = {
  address: 'EQDvau1tMockAddressExample00000000000000000000000', deployed: vaultStage !== 'none', depositTon: vaultStage === 'none' ? '0' : '3.25',
  closing: vaultStage === 'closing' || vaultStage === 'ready', withdrawAt: vaultStage === 'ready' ? sec(now) - 60 : vaultStage === 'closing' ? sec(now) + 17 * 3600 + 23 * 60 : 0,
  canFinish: false, minFirstTon: '0.1',
};
const exitGeo = { '5f0909b6648e4adbc08c4d89d9d31ed21d2349ba01ba3cddbea34ef9af2a324d': { countryCode: 'NL', city: 'Groningen' }, 'beab718659cea03fbe747c2f1e5ffbef4fd32e9a14bf550802d89b19138a1bf6': { countryCode: 'DE', city: 'Frankfurt am Main' } };
const exitLabels = { '5f0909b6648e4adbc08c4d89d9d31ed21d2349ba01ba3cddbea34ef9af2a324d': { name: 'Мой GCP', favorite: true } };
// exits used before, newest first, as the core's history returns them
const historyMock = [
  { peerId: '5f0909b6648e4adbc08c4d89d9d31ed21d2349ba01ba3cddbea34ef9af2a324d', addr: '34.158.189.116:443', startedAt: sec(Date.now()) - 3 * 3600, endedAt: sec(Date.now()) - 2 * 3600, updatedAt: sec(Date.now()) - 2 * 3600, readyMs: 640, bytesRx: 1.9e9, bytesTx: 85e6, refused: 309, refusedBy: { 'dial failed': 305, 'timed out': 4 }, remaining: 20.73e9, remainingAt: sec(Date.now()) - 2 * 3600, lastState: 'ok', pricePerMb: 49, endReason: 'stopped' },
  { peerId: '5f0909b6648e4adbc08c4d89d9d31ed21d2349ba01ba3cddbea34ef9af2a324d', addr: '34.158.189.116:443', startedAt: sec(Date.now()) - 5 * 3600, endedAt: sec(Date.now()) - 4.8 * 3600, updatedAt: sec(Date.now()) - 4.8 * 3600, readyMs: 820, bytesRx: 391e3, bytesTx: 307e3, refused: 6, lastState: 'ok', pricePerMb: 49, endReason: 'stopped' },
  { peerId: 'beab718659cea03fbe747c2f1e5ffbef4fd32e9a14bf550802d89b19138a1bf6', addr: '34.32.224.253:443', startedAt: sec(Date.now()) - 26 * 3600, endedAt: sec(Date.now()) - 25 * 3600, updatedAt: sec(Date.now()) - 25 * 3600, readyMs: 1450, bytesRx: 420e6, bytesTx: 12e6, refused: 4, lastState: 'ok', pricePerMb: 0, endReason: 'switched' },
  { peerId: '3df2ff7f53a1d4772d030a628c21028b20abebc573a5fcb692224ae7366b5140', addr: '', startedAt: sec(Date.now()) - 50 * 3600, endedAt: sec(Date.now()) - 49.5 * 3600, updatedAt: sec(Date.now()) - 49.5 * 3600, readyMs: 0, bytesRx: 0, bytesTx: 0, refused: 12, lastState: 'quota', pricePerMb: 98, endReason: 'app_closed' },
];
// ?market: a fuller list of exits in several countries, free and paid, as the market shows it
const MARKET = new URLSearchParams(location.search).has('market');
const marketExits = [
  ['NL', 'Amsterdam', 49, 94000, 28, 6, 6, 0.93],
  ['DE', 'Frankfurt am Main', 0, 52000, 41, 6, 6, 0.88],
  ['FI', 'Helsinki', 25, 71000, 47, 5, 6, 0.8],
  ['PL', 'Warsaw', 0, 18000, 63, 6, 6, 0.74],
  ['SE', 'Stockholm', 98, 120000, 52, 4, 6, 0.66],
].map(([countryCode, city, pricePerMb, measuredKbps, latencyMs, domainsOk, domainsTried, score], i) => ({
  peerId: hex(60 + i), countryCode, city, pricePerMb, claimedKbps: measuredKbps, measuredKbps, latencyMs, domainsOk, domainsTried, freeTestKb: pricePerMb ? 512 : 0, probes: 6, successes: 6, score, connected: false,
}));
const vpnMock = { running: false, listenAddr: '', relayPeerId: '', activeConns: 3, bytesRx: 48211000, bytesTx: 5120000, tunnelReady: false, tunnelNotice: '', exitState: '', refused: 0, lastRefusalReason: '', lastRefusalHost: '', lastRefusalAt: 0, autoSwitch: true, searching: false, switches: 0, lastSwitch: { from: '', to: '', reason: '', at: 0 }, wholeComputer: false, wholeComputerSupported: true, wholeComputerError: '', killSwitch: true };

// --- conversation log (Chat* methods and conv:change) ---------------------------------------------
// The preview's chats as the core's log serves them, with a few answers, comments, edits, deletes,
// reactions and pins to look at. Carol runs an old version and "Old Friends" has a member who
// does, so the hints for those show too.
const clog = {}; // chat id ('d:<peer>' | 'g:<group>') -> { ref, msgs (oldest first), unread, upgraded }
let clock = 0;
const evid = () => Array.from({ length: 32 }, () => ((Math.random() * 16) | 0).toString(16)).join('');
const phoneOf = (m) => { try { return (JSON.parse(m.metadata || '{}') || {}).phone || null; } catch (_) { return null; } };
function phoneSeed(k, c) {
  if (!new URLSearchParams(location.search).has('phone') || c.phoneSeeded || k !== 'g:grp_launch') return;
  c.phoneSeeded = true;
  c.msgs.push(lmsg(k, { author: ALICE, text: 'Игра: испорченный телефон', metadata: JSON.stringify({ phone: { v: 1, k: 'start', players: [ALICE, SELF, BOB, CAROL], word: 'кот в сапогах' } }) }));
}
// the others of the mock play after Self: a word, then a drawing
function phoneBots(k, c, root) {
  const start = c.msgs.find((m) => m.id === root);
  const sp = start && phoneOf(start);
  if (!sp) return;
  const done = c.msgs.filter((m) => m.thread === root && phoneOf(m)).length;
  const next = sp.players[done + 1];
  if (!next || next === SELF) return;
  const prevMsg = c.msgs.filter((m) => m.thread === root && phoneOf(m)).sort((a, b) => b.lamport - a.lamport)[0];
  const kind = phoneOf(prevMsg).k === 'draw' ? 'word' : 'draw';
  const body = { v: 1, k: kind, g: root, n: done + 1, prev: prevMsg.id };
  if (kind === 'word') body.w = 'гусь в шляпе';
  else body.d = { v: 1, layer: 0, strokes: [{ t: 0, w: 8, c: 6, tool: 'pen', p: 'ABAAgAICMAAA' }] };
  setTimeout(() => {
    logArrived(k, lmsg(k, { author: next, text: 'Ход в игре «испорченный телефон»', thread: root, metadata: JSON.stringify({ phone: body }) }));
    phoneBots(k, c, root);
  }, 1200);
}
function lmsg(chat, o) {
  const m = { id: evid(), conv: chat, author: SELF, ts: Date.now(), lamport: ++clock, type: 0, text: '', edited: false, deleted: false, pinned: false, reactions: [], ...o };
  m.mine = m.author === SELF;
  if (m.mine && chat.startsWith('d:') && !m.state) m.state = 'delivered';
  return m;
}
let mockInvites = 2; // ACCOUNT-EXPORT-HARDEN: the invitations that copies hold
const keyOf = (ref) => (ref.kind === 'group' ? 'g:' : 'd:') + ref.id;
function chatOf(ref) {
  const k = keyOf(ref);
  // a contact or a group with nothing written yet
  if (!clog[k] && (ref.kind === 'dm' || groups.some((g) => g.id === ref.id))) clog[k] = { ref: { kind: ref.kind, id: ref.id }, msgs: [], unread: 0, upgraded: true };
  if (!clog[k]) throw new Error('unknown chat');
  return clog[k];
}
const find = (c, id) => {
  const m = c.msgs.find((x) => x.id === id);
  if (!m) throw new Error('not found');
  return m;
};
// what the core says a message is, and the file it offers (the two metadata formats as one)
function kindOf(m) {
  if (m.type === 100) return { kind: 'system' };
  if ((m.text || '').startsWith('fogcall://')) return { kind: 'call' };
  let meta = {};
  try { meta = m.metadata ? JSON.parse(m.metadata) : {}; } catch (_) { /* not JSON */ }
  if (meta.group_file) return { kind: 'file', file: { id: meta.group_file.id, name: meta.group_file.name, size: Number(meta.group_file.size) || 0, mime: meta.group_file.mime || '' } };
  if (m.type === 4) return { kind: 'file', file: { id: meta.custom?.fid || '', name: meta.file_name || m.text, size: Number(meta.file_size) || 0, mime: meta.mime_type || '', thumb: meta.custom?.thumb, w: meta.custom?.tw, h: meta.custom?.th } };
  return { kind: 'text' };
}
// the ranks of the group service: the preview plays the core, which decides who may do what
const RANKS = { owner: 100, admin: 50, moderator: 25, member: 10, subscriber: 10, restricted: 1 };
function shown(c, m) {
  const row = convOf(keyOf(c.ref), false);
  const v = {
    ...m,
    ...kindOf(m),
    reactions: m.reactions.filter((r) => r.by.length).map((r) => {
      const at = r.by.map((p) => (r.at || {})[p]);
      // an old core has no reaction times: leave the field out, so the preview does not burst it
      return { emoji: r.emoji, by: [...r.by], count: r.by.length, mine: r.by.includes(SELF), ...(at.every(Number.isFinite) ? { at } : {}) };
    }),
    replies: c.msgs.filter((x) => x.thread === m.id && !x.deleted).length,
  };
  const live = !m.deleted;
  const mod = c.ref.kind === 'group' && (RANKS[row.role] || 0) >= RANKS.moderator;
  v.can = {
    edit: row.upgraded && live && m.mine && v.kind === 'text',
    delete: row.upgraded && live && (m.mine || mod),
    pin: live && !m.thread && row.can.pin,
    react: live && row.can.react,
    reply: live && row.can.send,
  };
  if (m.deleted) Object.assign(v, { text: '', metadata: '', reactions: [], file: undefined });
  return v;
}
function convOf(k, withLast = true) {
  const c = clog[k];
  const top = c.msgs.filter((m) => !m.thread);
  const last = top[top.length - 1];
  const d = {
    ref: c.ref, conv: k, lastTs: last ? last.ts : 0, unread: c.unread, upgraded: c.upgraded,
    request: c.ref.kind === 'dm' && !contacts.some((x) => x.peer_id === c.ref.id),
    asks: c.ref.kind === 'dm' && privacyMock.requests.some((x) => x.peer_id === c.ref.id),
  };
  if (c.ref.kind === 'dm') {
    const ct = contacts.find((x) => x.peer_id === c.ref.id);
    const rq = privacyMock.requests.find((x) => x.peer_id === c.ref.id);
    const blocked = privacyMock.blocked.some((b) => b.peer_id === c.ref.id);
    const pub = ct?.pub_key || rq?.pub_key || '';
    Object.assign(d, { kind: 'direct', name: ct?.alias || c.ref.id.slice(0, 8), peerId: c.ref.id, pubKey: pub, online: !!ct?.is_online, blocked, avatar: ct?.avatar || '',
      can: { send: !blocked, files: !blocked && !!pub, react: c.upgraded && !blocked, pin: c.upgraded, call: !blocked && !!pub } });
  } else {
    const g = groups.find((x) => x.id === c.ref.id) || {};
    const rank = RANKS[g.myRole] || 0;
    const send = !g.readOnly;
    Object.assign(d, { kind: g.kind === 'channel' ? 'channel' : 'group', name: g.title, title: g.title, role: g.myRole, members: g.members,
      pending: g.pending || '', requests: rank >= RANKS.admin ? joinRequests.length : 0,
      can: { send, files: send, links: send, threads: true, react: c.upgraded && !!g.myRole, pin: c.upgraded && rank >= RANKS.moderator, manage: rank >= RANKS.admin,
        channels: rank >= RANKS.admin, roles: rank >= RANKS.admin, invite: true, call: true, stream: true } });
  }
  if (withLast && last) d.last = shown(c, last);
  return d;
}
const logChanged = (k, ...msgs) => emit('conv:change', { ref: clog[k].ref, conversation: convOf(k), messages: msgs.map((m) => shown(clog[k], m)) });
function logArrived(k, m) {
  clog[k].msgs.push(m);
  if (!m.mine && !m.thread) clog[k].unread++;
  const root = m.thread && clog[k].msgs.find((x) => x.id === m.thread);
  logChanged(k, m, ...(root ? [root] : []));
}
// a seeded reaction carries the time of each person, so the dev preview can show a combo
// the totals of a mock poll, as the core's Render makes them
const tallyPoll = (m, self) => {
  const d = m.pollDef;
  const options = d.options.map((text) => ({ text, count: 0, by: [] }));
  let voters = 0;
  for (const [who, ch] of Object.entries(d.votes)) {
    if (!ch.length) continue;
    voters++;
    for (const i of ch) { options[i].count++; options[i].by.push(who); }
  }
  return { question: d.question, options, multi: d.multi, closed: d.closed, voters, mine: d.votes[self] || undefined };
};
const reactWith = (m, emoji, ...by) => {
  const at = {};
  const t0 = Date.now() - by.length * 5000;
  by.forEach((who, i) => { at[who] = t0 + i * 5000; });
  m.reactions.push({ emoji, by, at });
};

(function seedLog() {
  for (const [peer, list] of Object.entries(history)) {
    const k = 'd:' + peer;
    clog[k] = {
      ref: { kind: 'dm', id: peer }, unread: 0, upgraded: peer !== CAROL,
      msgs: list.map((h) => lmsg(k, { author: h.is_mine ? SELF : peer, ts: h.timestamp * 1000, text: h.text, type: h.type || 0, metadata: h.metadata, state: h.pending ? 'relayed' : undefined })),
    };
  }
  const al = clog['d:' + ALICE].msgs;
  const byText = (s) => al.find((m) => m.text.startsWith(s));
  byText('Morning!').pinned = true;
  byText('Morning!').pinnedAt = now - 2 * 24 * 60 * min;
  byText('Yes, the 10-node').edited = true;
  byText('Yes, the 10-node').editedAt = now - 26 * 60 * min + 5 * min;
  byText('Heal time').replyTo = byText('Hey! Did you see').id;
  reactWith(byText('Nice. Want to jump'), '👍', SELF);
  reactWith(byText('Hey! Did you see'), '🔥', SELF, ALICE);
  const gone = lmsg('d:' + ALICE, { author: ALICE, ts: now - 13 * min, text: 'wrong chat, sorry', deleted: true });
  al.splice(al.indexOf(byText('Nice. Want to jump')), 0, gone);
  const root = byText('Morning!');
  al.push(
    lmsg('d:' + ALICE, { author: SELF, ts: root.ts + 30 * min, text: 'The anti-DPI notes are out of date, I will fix the REALITY part', thread: root.id }),
    lmsg('d:' + ALICE, { author: ALICE, ts: root.ts + 34 * min, text: 'Thanks! Ping me when it is up', thread: root.id }),
  );
  clog['d:' + ALICE].unread = 2;
  // link cards (CHAT-LINK-CARDS-1): a contact link, a join link, and one's own group invitation
  al.push(
    lmsg('d:' + ALICE, { author: ALICE, ts: now - 6 * min, text: 'fogcontact1:eyJuIjogIkFubmEgSXZhbm92YSIsICJrIjogImFiYWJhYmFiYWJhYmFiYWJhYmFiYWJhYmFiYWJhYmFiYWJhYmFiYWJhYmFiYWJhYmFiYWJhYmFiYWJhYmFiYWIifQ' }),
    lmsg('d:' + ALICE, { author: ALICE, ts: now - 5 * min, text: 'Enter here: echofog://join?v=2&a=203.0.113.5:443&id=cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd thanks' }),
    lmsg('d:' + ALICE, { author: SELF, ts: now - 4 * min, text: 'echofog-group:2:eyJnIjoiZ3gifQ' }),
  );
  // ?tones (or ?tones=200): toned messages at the end of the chat with Alice, to look at the tones and measure a long feed
  const toned = new URLSearchParams(location.search).get('tones');
  if (toned !== null) {
    const words = { whisper: 'только между нами', shout: 'это был бой', cry: 'сервер опять упал', sad: 'жаль, что так вышло', scared: 'там кто-то есть?', joy: 'ну наконец-то!', sarcasm: 'отличный план', love: 'спасибо большое', mystic: 'ответ уже близко' };
    for (let i = 0; i < (Number(toned) || 9); i++) {
      const name = Object.keys(words)[i % 9];
      al.push(lmsg('d:' + ALICE, { author: i % 2 ? SELF : ALICE, ts: now - 5000 + i, text: words[name], metadata: JSON.stringify({ tone: name }) }));
    }
  }
  // a long history with Carol: pages of it load as the chat scrolls up
  clog['d:' + CAROL].msgs.unshift(...Array.from({ length: 120 }, (_, i) => lmsg('d:' + CAROL, {
    author: i % 3 ? CAROL : SELF, ts: now - (40 - i / 4) * 24 * 60 * min, text: `Old message #${i + 1}`,
  })));
  clog['d:' + DAVE].unread = 1;

  const k = 'g:' + GROUP;
  clog[k] = {
    ref: { kind: 'group', id: GROUP }, unread: 1, upgraded: true,
    msgs: groupMsgs.map((g) => lmsg(k, {
      author: g.sender, ts: g.timestamp, text: g.text,
      metadata: g.file ? JSON.stringify({ group_file: { id: g.file.id, name: g.file.name, size: g.file.size } }) : undefined,
    })),
  };
  const gm = clog[k].msgs;
  const gText = (s) => gm.find((m) => m.text.startsWith(s));
  reactWith(gText('Release candidate'), '🔥', ALICE, BOB, CAROL, DAVE, SELF);
  reactWith(gText('Release candidate'), '🚀', DAVE);
  Object.assign(gText('Great. Let us do'), { pinned: true, pinnedAt: now - 29 * min });
  const guide = gText('Node runner guide');
  gm.push(
    lmsg(k, { author: CAROL, ts: guide.ts + 3 * min, text: 'Does it cover ARM boards?', thread: guide.id }),
    lmsg(k, { author: BOB, ts: guide.ts + 5 * min, text: 'Yes, the image is multi-arch now', thread: guide.id }),
    lmsg(k, { author: ALICE, ts: guide.ts + 9 * min, text: 'Tested on a Pi 5, works', thread: guide.id }),
  );
  gText('Works for me').replyTo = gText('Great. Let us do').id;

  groups.push({ id: 'grp_old', title: 'Old Friends', kind: 'group', members: 3, myRole: 'member', readOnly: false, description: '', pending: 'approval' });
  clog['g:grp_old'] = {
    ref: { kind: 'group', id: 'grp_old' }, unread: 0, upgraded: false,
    msgs: [
      lmsg('g:grp_old', { author: CAROL, ts: now - 5 * 60 * min, text: 'Board games on Friday?' }),
      lmsg('g:grp_old', { author: SELF, ts: now - 4 * 60 * min, text: 'In!' }),
    ],
  };
  // the clocks follow the times of the seeded messages
  clock = 0;
  Object.values(clog).flatMap((c) => c.msgs).sort((a, b) => a.ts - b.ts).forEach((m) => { m.lamport = ++clock; });
  Object.values(clog).forEach((c) => c.msgs.sort((a, b) => a.lamport - b.lamport));
})();

const NOT_UPGRADED = 'not every member of this group has updated the app yet';

// The launch group is a space: two text channels and a voice room with a call going on.
const spaceChans = {
  [GROUP]: [
    { id: 'dev', name: 'dev', voice: false, topic: 'builds, bugs, releases', position: 0 },
    { id: 'design', name: 'design', voice: false, position: 1, slowSecs: 30 },
    { id: 'news', name: 'announcements', voice: false, readOnly: true, position: 2 },
    { id: 'lounge', name: 'Lounge', voice: true, position: 0, call: { room: 'lounge', callId: 'call_room_demo', coordinator: BOB, from: BOB, startedAt: sec(Date.now()) - 300, members: [BOB, CAROL] } },
    { id: 'stream', name: 'Stream', voice: true, stream: true, position: 1 },
  ],
};
// the main channel's settings, and the roles a group defined, by group
const joinRequests = [{ peerId: hex(77), ts: sec(Date.now()) - 600, invite: 'stream viewers' }];
const modLog = [
  { ts: Date.now() - 3600e3, actor: ALICE, action: 'delete', target: BOB, message: 'g1', channel: '' },
  { ts: Date.now() - 7200e3, actor: SELF, action: 'roleDefined', role: 'helper', detail: 'Helper' },
  { ts: Date.now() - 86400e3, actor: ALICE, action: 'admit', target: CAROL },
  { ts: Date.now() - 2 * 86400e3, actor: SELF, action: 'roster' },
];
const groupInvites = {
  [GROUP]: [{ n: 'a1b2c3d4e5f60718293a4b5c6d7e8f90', label: 'stream viewers', exp: sec(Date.now()) + 3 * 86400, uses: 25, used: 7, role: '', issuer: ALICE, mine: false }],
};
const mainChans = { [GROUP]: { name: '', topic: 'everything else', readOnly: false, slowSecs: 0, open: '' } };
const BUILTIN_ROLES = [
  { id: 'owner', rank: 100, perms: 0x7fff }, { id: 'admin', rank: 50, perms: 0x7fff & ~(1 << 8) },
  { id: 'moderator', rank: 25, perms: 0x3607 | (1 << 4) | (1 << 5) | (1 << 11) }, { id: 'member', rank: 10, perms: 0x3607 }, { id: 'restricted', rank: 1, perms: 1 << 12 },
];
const groupRoles = { [GROUP]: { helper: { id: 'helper', title: 'Helper', color: 0x46a758, rank: 30, perms: 0x3607 | (1 << 11) } } };
(function seedChannels() {
  const k = 'g:' + GROUP;
  const t0 = Date.now() - 40 * 60 * 1000;
  clog[k].msgs.push(
    lmsg(k, { author: BOB, ts: t0, text: 'Moving the relay discussion here', channel: 'dev', lamport: ++clock }),
    lmsg(k, { author: ALICE, ts: t0 + 60000, text: 'The flake is in the reconnect path, PR soon', channel: 'dev', lamport: ++clock }),
    lmsg(k, { author: CAROL, ts: t0 + 120000, text: 'New icons are in the drive', channel: 'design', lamport: ++clock }),
  );
})();
// the faces of the mock's pose sets (MSG-AVA-1): a PNG of a circle with eyes and a mouth that is closed or open
const ownPoses = ['', '', '', '', '', ''];
function faceB64(open, hue, wide = 0) {
  const c = document.createElement('canvas');
  c.width = c.height = 128;
  const g = c.getContext('2d');
  g.fillStyle = `hsl(${hue} 70% 55%)`;
  g.beginPath(); g.arc(64, 64, 58, 0, 7); g.fill();
  g.fillStyle = '#222';
  g.beginPath(); g.arc(44, 52, 7, 0, 7); g.arc(84, 52, 7, 0, 7); g.fill();
  if (open) { g.beginPath(); g.ellipse(64, 90, wide ? 24 : 14, wide ? 22 : 14, 0, 0, 7); g.fill(); } else { g.fillRect(46, 88, 36, 5); }
  return c.toDataURL('image/png').split(',')[1];
}

const roomThrows = { on: true, scrawl: true, danmaku: true, dice: true };
// ?peer=a and ?peer=b in two windows: what one sends the other gets as an event of another person (the screens are
// real, the node is not): the way to see two clients over one stream without a core
const PEER = new URLSearchParams(location.search).get('peer');
const peerChan = PEER && typeof BroadcastChannel === 'function' ? new BroadcastChannel('echofog-mock-peers') : null;
const peerOut = (ev) => peerChan?.postMessage({ from: PEER, ev });
if (peerChan) {
  peerChan.onmessage = (m) => {
    if (!m.data || m.data.from === PEER) return;
    emit('group:event', { ...m.data.ev, from: PEER === 'a' ? BOB : ALICE });
  };
}
const chanUnread = { dev: 2, design: 1 };
// protocol 2 (T11.3e): a text channel carries its last message and how many unread ones mention me
const chanMentions = { dev: 1 };
const chanLast = { dev: { id: 'cl1', author: BOB, text: 'The build is green, merging', ts: Date.now() - 12 * 60000 }, design: { id: 'cl2', author: ALICE, text: 'New palette is in the shared file', ts: Date.now() - 55 * 60000 } };

// a photo Alice sent, with the thumbnail that travels with the offer
(function seedPhoto() {
  const c = document.createElement('canvas');
  c.width = 192; c.height = 128;
  const g = c.getContext('2d');
  const sky = g.createLinearGradient(0, 0, 0, 128);
  sky.addColorStop(0, '#ff9a5a'); sky.addColorStop(1, '#5b3fa3');
  g.fillStyle = sky; g.fillRect(0, 0, 192, 128);
  g.fillStyle = '#ffd36b'; g.beginPath(); g.arc(96, 86, 22, 0, Math.PI * 2); g.fill();
  g.fillStyle = '#1d1a3a'; g.fillRect(0, 96, 192, 32);
  const thumb = c.toDataURL('image/jpeg', 0.7).split(',')[1];
  const k = 'd:' + ALICE;
  clog[k].msgs.push(lmsg(k, {
    author: ALICE, ts: Date.now() - 3 * 60 * 1000, text: 'sunset.jpg', type: 4, lamport: ++clock,
    metadata: JSON.stringify({ file_name: 'sunset.jpg', file_size: 2400000, mime_type: 'image/jpeg', custom: { fid: 'photo1', thumb, tw: 192, th: 128 } }),
  }));
})();
Object.assign(impl, {
  // every contact, request and group, written to or not, as the core lists them
  ChatList: () => {
    contacts.forEach((c) => chatOf({ kind: 'dm', id: c.peer_id }));
    privacyMock.requests.forEach((r) => chatOf({ kind: 'dm', id: r.peer_id }));
    groups.forEach((g) => chatOf({ kind: 'group', id: g.id }));
    return Object.keys(clog).map((k) => convOf(k)).sort((a, b) => b.lastTs - a.lastTs);
  },
  ChatHistory: (ref, cursor, limit) => {
    const c = chatOf(ref);
    if (ref.kind === 'group') phoneSeed(keyOf(ref), c);
    const rev = c.msgs.filter((m) => !m.thread && (m.channel || '') === (ref.channel || '')).sort((a, b) => b.lamport - a.lamport);
    const from = cursor ? rev.findIndex((m) => m.id === cursor) + 1 : 0;
    const page = rev.slice(from, from + (limit || 50));
    return { messages: page.map((m) => shown(c, m)), next: from + page.length < rev.length ? page[page.length - 1].id : '' };
  },
  // MSG-FUN-3: a broken telephone game. `?phone` puts a start into the first group (Alice, Self, Bob, Carol); the moves of the
  // others are the mock's. The real node judges the thread; this resolves it in the simplest way, in order.
  PhoneGame: (ref, game) => {
    const c = chatOf(ref);
    const start = c.msgs.find((m) => m.id === game);
    const sp = start && phoneOf(start);
    if (!sp || sp.k !== 'start') throw new Error('not a game');
    const players = sp.players;
    const chain = [{ id: start.id, n: 0, kind: 'word', author: players[0], word: sp.word }];
    const turns = [];
    let prev = start.id;
    let last = 'word';
    for (let n = 1; n < players.length; n++) {
      const mv = c.msgs.find((m) => m.thread === game && m.author === players[n] && (phoneOf(m) || {}).n === n && ['draw', 'word'].includes((phoneOf(m) || {}).k) && (phoneOf(m) || {}).k === (last === 'word' ? 'draw' : 'word'));
      if (!mv) {
        const kind = last === 'word' ? 'draw' : 'word';
        turns.push({ n, player: players[n], status: 'open' });
        for (let k = n + 1; k < players.length; k++) turns.push({ n: k, player: players[k], status: 'wait' });
        return { game, players, chain, turns, over: false, open: { n, player: players[n], kind, on: chain[chain.length - 1].id, prev, openedMs: Date.now() - 5000, limitMs: kind === 'draw' ? 120000 : 45000 }, self: SELF, nowMs: Date.now() };
      }
      const p = phoneOf(mv);
      chain.push({ id: mv.id, n, kind: p.k, author: mv.author, word: p.w, doodle: p.d });
      turns.push({ n, player: players[n], status: 'done', id: mv.id });
      prev = mv.id;
      last = p.k;
    }
    return { game, players, chain, turns, over: true, self: SELF, nowMs: Date.now() };
  },
  ChatThread: (ref, root) => {
    const c = chatOf(ref);
    return { messages: c.msgs.filter((m) => m.thread === root).sort((a, b) => a.lamport - b.lamport).map((m) => shown(c, m)), next: '' };
  },
  // CHAT-SEARCH-1: the preview plays the core: whole words and word beginnings, no case, "ё" is "е"; the newest first
  ChatSearch: (ref, query, cursor, limit) => {
    const fold = (x) => (x || '').toLowerCase().replace(/ё/g, 'е');
    const terms = fold(query).split(/[^\p{L}\p{N}_]+/u).filter(Boolean).slice(0, 8);
    if (!terms.length) return { hits: [], next: '' };
    const hit = [];
    for (const c of Object.values(clog)) {
      if (ref && ref.kind && (keyOf(c.ref) !== keyOf(ref) || (ref.channel || '') !== '' && false)) continue;
      for (const m of c.msgs) {
        if (m.deleted || m.thread || m.type === 100 || (ref && ref.kind && (m.channel || '') !== (ref.channel || ''))) continue;
        const words = fold(m.text).split(/[^\p{L}\p{N}_]+/u).filter(Boolean);
        if (!terms.every((t) => words.some((w) => w.startsWith(t)))) continue;
        const marks = [];
        const chars = Array.from(fold(m.text));
        const re = /[\p{L}\p{N}_]+/gu;
        let w;
        const plain = chars.join('');
        while ((w = re.exec(plain))) if (terms.some((t) => w[0].startsWith(t))) { const from = Array.from(plain.slice(0, w.index)).length; marks.push([from, from + Array.from(w[0]).length]); }
        hit.push({ ref: { kind: c.ref.kind, id: c.ref.id, ...(m.channel ? { channel: m.channel } : {}) }, message: shown(c, m), snippet: m.text, marks, at: m.lamport });
      }
    }
    hit.sort((a, b) => b.at - a.at);
    const from = cursor ? Number(cursor) : 0;
    const n = limit || 30;
    const page = hit.slice(from, from + n).map(({ at, ...h }) => h);
    return { hits: page, next: from + n < hit.length ? String(from + n) : '' };
  },
  ChatPins: (ref) => {
    const c = chatOf(ref);
    return c.msgs.filter((m) => m.pinned && !m.deleted).sort((a, b) => b.pinnedAt - a.pinnedAt).map((m) => shown(c, m));
  },
  ChatMessage: (ref, id) => { const c = chatOf(ref); return shown(c, find(c, id)); },
  ChatSendVoice: (ref, req) => {
    const k = keyOf(ref);
    const dur = Math.max(1000, atob(req.levels || '').length * 20);
    const wave = Array.from({ length: 48 }, (_, i) => (atob(req.levels || '') || '@').charCodeAt(Math.floor((i * (atob(req.levels || '') || '@').length) / 48)));
    const fid = Array.from({ length: 32 }, () => Math.floor(Math.random() * 16).toString(16)).join('');
    const m = lmsg(k, { text: 'Голосовое сообщение', metadata: JSON.stringify({ voice: { fid, dur, wave } }), replyTo: req.replyTo || undefined, thread: req.thread || undefined, channel: ref.channel || undefined, state: ref.kind === 'dm' ? 'sent' : undefined, file: ref.kind === 'group' ? { id: fid, name: 'voice.ogg', size: 4000, mime: 'audio/ogg' } : undefined });
    const c = chatOf(ref);
    c.msgs.push(m);
    voiceClips.set(m.id, req.audio);
    logChanged(k, m);
    return shown(c, m);
  },
  ChatVoiceClip: (ref, id) => {
    if (!voiceClips.has(id)) throw new Error('Голосового сообщения нет на этом устройстве');
    return { audio: voiceClips.get(id) };
  },
  ChatDraftPut: (d) => { if (d.text || d.replyId) mockDrafts.set(d.key, d); else mockDrafts.delete(d.key); },
  ChatDrafts: () => [...mockDrafts.values()],
  ChatSend: (ref, req) => {
    const c = chatOf(ref);
    const k = keyOf(ref);
    if (!c.upgraded && ref.kind === 'group' && (req.replyTo || req.thread)) throw new Error(NOT_UPGRADED);
    if (!req.text || req.text.length > 16384) throw new Error('bad event body');
    const offline = ref.id === CAROL;
    const m = lmsg(k, { text: req.text, metadata: req.metadata || undefined, replyTo: req.replyTo || undefined, thread: req.thread || undefined, channel: ref.channel || undefined, state: ref.kind === 'dm' ? (offline ? 'relayed' : 'sent') : undefined });
    c.msgs.push(m);
    const root = m.thread && c.msgs.find((x) => x.id === m.thread);
    logChanged(k, m, ...(root ? [root] : []));
    if (ref.kind === 'dm' && !offline) {
      setTimeout(() => { m.state = 'delivered'; emit('message:state', { peer_id: ref.id, id: m.id, state: 'delivered' }); logChanged(k, m); }, 900);
      // Alice reads at once
      if (ref.id === ALICE) setTimeout(() => { if (privacyMock.receipts !== false) { m.state = 'read'; logChanged(k, m); } }, 2500);
    }
    if (m.thread && (req.metadata || '').includes('"phone"')) phoneBots(k, c, m.thread);
    if (ref.id === ALICE && !m.thread) {
      // Alice likes it, and answers a question with a quote
      setTimeout(() => { reactWith(m, '👍', ALICE); logChanged(k, m); }, 1800);
      if (req.text.trim().endsWith('?')) setTimeout(() => logArrived(k, lmsg(k, { author: ALICE, text: 'Good question, let me check', replyTo: m.id })), 3200);
    }
    return shown(c, m);
  },
  ChatEdit: (ref, id, text) => {
    const c = chatOf(ref);
    if (!c.upgraded && ref.kind === 'group') throw new Error(NOT_UPGRADED);
    const m = find(c, id);
    if (!m.mine || m.deleted) throw new Error('not allowed');
    if (!text) throw new Error('bad event body');
    Object.assign(m, { text, edited: true, editedAt: Date.now() });
    logChanged(keyOf(ref), m);
    return null;
  },
  ChatDelete: (ref, id) => {
    const c = chatOf(ref);
    if (!c.upgraded && ref.kind === 'group') throw new Error(NOT_UPGRADED);
    const m = find(c, id);
    const mod = ref.kind === 'group' && ['owner', 'admin', 'moderator'].includes(groups.find((g) => g.id === ref.id)?.myRole);
    if (!m.mine && !mod) throw new Error('not allowed');
    Object.assign(m, { deleted: true, deletedBy: SELF, pinned: false });
    logChanged(keyOf(ref), m);
    return null;
  },
  ChatReact: (ref, id, emoji, on) => {
    const c = chatOf(ref);
    if (!c.upgraded && ref.kind === 'group') throw new Error(NOT_UPGRADED);
    const m = find(c, id);
    let r = m.reactions.find((x) => x.emoji === emoji);
    if (!r) m.reactions.push((r = { emoji, by: [], at: {} }));
    r.by = r.by.filter((p) => p !== SELF);
    r.at = { ...(r.at || {}) };
    if (on) { r.by.push(SELF); r.at[SELF] = Date.now(); } else delete r.at[SELF];
    m.reactions.sort((a, b) => (a.emoji < b.emoji ? -1 : 1));
    logChanged(keyOf(ref), m);
    return null;
  },
  ChatForward: (src, id, dst) => {
    const m = find(chatOf(src), id);
    const meta = m.metadata ? JSON.parse(m.metadata) : {};
    meta.fwd ||= { from: m.mine ? 'me' : String(m.author || '').slice(0, 8) };
    return impl.ChatSend(dst, { text: m.text, replyTo: '', thread: '', metadata: JSON.stringify(meta) });
  },
  // polls: the mock tallies like the core (the latest vote of a person, none after the close)
  ChatPollSend: (ref, req) => {
    const c = chatOf(ref);
    const k = keyOf(ref);
    if (!req.question || (req.options || []).length < 2 || req.options.length > 10) throw new Error('bad poll');
    const m = lmsg(k, { text: req.question, channel: ref.channel || undefined });
    m.pollDef = { question: req.question, options: req.options, multi: !!req.multi, votes: {}, closed: false };
    m.poll = tallyPoll(m, SELF);
    c.msgs.push(m);
    logChanged(k, m);
    return shown(c, m);
  },
  ChatPollVote: (ref, id, choices) => {
    const m = find(chatOf(ref), id);
    if (!m.pollDef || m.pollDef.closed) return null;
    m.pollDef.votes[SELF] = choices;
    m.poll = tallyPoll(m, SELF);
    logChanged(keyOf(ref), m);
    return null;
  },
  ChatPollClose: (ref, id) => {
    const m = find(chatOf(ref), id);
    if (!m.mine || !m.pollDef) throw new Error('not allowed');
    m.pollDef.closed = true;
    m.poll = tallyPoll(m, SELF);
    logChanged(keyOf(ref), m);
    return null;
  },
  ChatPin: (ref, id, on) => {
    const c = chatOf(ref);
    if (!c.upgraded && ref.kind === 'group') throw new Error(NOT_UPGRADED);
    const m = find(c, id);
    Object.assign(m, { pinned: on, pinnedAt: Date.now(), pinnedBy: SELF });
    logChanged(keyOf(ref), m);
    return null;
  },
  ChatVoiceRoster: (ref, channel) => ((spaceChans[ref.id] || []).find((x) => x.id === channel)?.call?.members || []).map((peerId) => ({ peerId, muted: false })),
  ChatChannels: (ref) => {
    const g = groups.find((x) => x.id === ref.id);
    const manager = ['owner', 'admin'].includes(g?.myRole);
    return (spaceChans[ref.id] || []).slice().sort((a, b) => (a.position || 0) - (b.position || 0))
      .map((ch) => ({ ...ch, unread: chanUnread[ch.id] || 0, lastTs: chanLast[ch.id]?.ts || 0, mentions: chanMentions[ch.id] || 0, last: ch.voice || ch.category ? undefined : chanLast[ch.id], canSend: !ch.category && (!ch.readOnly || manager), canJoin: !!ch.voice, call: ch.voice ? ch.call : undefined }));
  },
  ChatChannelSave: (ref, spec) => {
    const g = groups.find((x) => x.id === ref.id);
    if (!['owner', 'admin'].includes(g?.myRole)) throw new Error('not allowed');
    const list = (spaceChans[ref.id] = spaceChans[ref.id] || []);
    const ch = list.find((x) => x.id === spec.id) || { id: spec.id || 'c' + Date.now().toString(36), voice: spec.voice, position: list.length };
    Object.assign(ch, { name: spec.name, topic: spec.topic || '', readOnly: !!spec.readOnly || (!!spec.broadcast && !spec.voice), broadcast: !!spec.broadcast && !spec.voice && !ch.category, parent: spec.parent || '', slowSecs: spec.slowSecs || 0, category: ch.category ?? !!spec.category, overrides: spec.overrides || [] });
    if (!list.includes(ch)) list.push(ch);
    return { ...ch, unread: 0, lastTs: 0 };
  },
  ChatChannelMove: (ref, id, index) => {
    const list = spaceChans[ref.id] || [];
    const ch = list.find((x) => x.id === id);
    const kind = (x) => (x.category ? 2 : x.voice ? 1 : 0);
    const same = list.filter((x) => kind(x) === kind(ch) && x.id !== id).sort((a, b) => a.position - b.position);
    same.splice(index, 0, ch);
    same.forEach((x, i) => { x.position = i; });
    return null;
  },
  ChatThreads: (ref) => {
    const c = chatOf(ref);
    return c.msgs.filter((m) => !m.thread && (m.channel || '') === (ref.channel || '') && c.msgs.some((x) => x.thread === m.id))
      .map((m) => shown(c, m)).sort((a, b) => b.ts - a.ts);
  },
  ChatThreadTitle: (ref, root, title) => {
    const c = chatOf(ref);
    const m = find(c, root);
    m.threadTitle = title;
    logChanged(keyOf(ref), m);
    return null;
  },
  ChatAttachments: (ref) => {
    const c = chatOf(ref);
    const out = { media: [], files: [], links: [] };
    for (const m of [...c.msgs].reverse()) {
      if (m.deleted) continue;
      const v = shown(c, m);
      if (v.file) (/\.(png|jpe?g|gif|webp|mp4|mov)$/i.test(v.file.name) || /^(image|video)\//.test(v.file.mime || '') ? out.media : out.files).push(v);
      for (const u of (m.text || '').match(/https?:\/\/[^\s]+/g) || []) out.links.push({ url: u, messageId: m.id, author: m.author, mine: m.mine, ts: m.ts });
    }
    return out;
  },
  ContactSafety: (peer) => {
    const ct = contacts.find((x) => x.peer_id === peer);
    if (!ct) throw new Error('not a contact');
    return { code: '90968 23599 30034 16854 52739 65524 30725 17138 87214 17649 45324 46678', verified: !!ct.verified };
  },
  SetContactVerified: (peer, on) => {
    const ct = contacts.find((x) => x.peer_id === peer);
    if (!ct) throw new Error('not a contact');
    ct.verified = on;
    return null;
  },
  SetContactProfile: (peer, alias, avatar) => {
    const ct = contacts.find((x) => x.peer_id === peer);
    if (!ct) throw new Error('not a contact');
    if (alias) ct.alias = alias;
    ct.avatar = avatar;
    return null;
  },
  LeaveRoomCall: (gid, room) => { const ch = (spaceChans[gid] || []).find((x) => x.id === room); if (ch?.call) ch.call.members = (ch.call.members || []).filter((p) => p !== SELF); return null; },
  ChatChannelRemove: (ref, id) => {
    spaceChans[ref.id] = (spaceChans[ref.id] || []).filter((x) => x.id !== id);
    spaceChans[ref.id].forEach((x) => { if (x.parent === id) x.parent = ''; });
    if (mainChans[ref.id]?.parent === id) mainChans[ref.id].parent = '';
    return null;
  },
  StartRoomCall: (gid, room) => {
    const ch = (spaceChans[gid] || []).find((x) => x.id === room);
    if (!ch.call) ch.call = { room, callId: 'call_room_' + room, coordinator: SELF, from: SELF, startedAt: sec(Date.now()), members: [] };
    if (!ch.call.members.includes(SELF)) ch.call.members.push(SELF);
    return ch.call;
  },
  // CALL-EVENTS-1: a throw reaches this screen as a call event; a second client (Bob) answers with one of his
  // own a moment later, and the room's moderator may switch throws off
  ThrowRoomReaction: (gid, room, callId, target, kind) => {
    if (!roomThrows.on) throw new Error('app: throws are off in this room');
    emit('group:event', { kind: 'callthrow', groupId: gid, room, from: SELF, callId, throw: kind, target });
    if (new URLSearchParams(location.search).has('twoclients')) {
      setTimeout(() => emit('group:event', { kind: 'callthrow', groupId: gid, room, from: BOB, callId, throw: 'heart', target: SELF }), 900);
    }
    return null;
  },
  // MSG-FUN-4, MSG-DANMAKU-1: scrawls and running comments over the stream. The mock's node sends them back to this
  // screen as the real one does (with the colour of the sender's node ID), and refuses what the room has off.
  SendRoomScrawl: (gid, room, callId, width, points) => {
    if (!roomThrows.scrawl) throw new Error('В этой комнате это отключено');
    emit('group:event', { kind: 'callscrawl', groupId: gid, room, from: SELF, callId, scrawl: { color: personColor(SELF), width, points } });
    peerOut({ kind: 'callscrawl', groupId: gid, room, callId, scrawl: { color: personColor(PEER === 'a' ? BOB : ALICE), width, points } });
    return null;
  },
  SendRoomDanmaku: (gid, room, callId, text, tone) => {
    if (!roomThrows.danmaku) throw new Error('В этой комнате это отключено');
    emit('group:event', { kind: 'calldanmaku', groupId: gid, room, from: SELF, callId, danmaku: { text, tone } });
    peerOut({ kind: 'calldanmaku', groupId: gid, room, callId, danmaku: { text, tone } });
    return null;
  },
  // MSG-DICE-1: a fair roll. The real node runs commit and reveal among the people of the call; the mock only shows the
  // screen's side: the roll opens, and a moment later a verified result of the same shape arrives (`?dicevoid`: a roll
  // that did not count, to see that card). The number here is the mock's, not a fair one.
  RollDice: (gid, room, callId, sides) => {
    if (!roomThrows.dice) throw new Error('Кубики в этой комнате выключены');
    const roll = Math.random().toString(16).slice(2).padEnd(32, '0').slice(0, 32);
    const base = { groupId: gid, room, from: SELF, callId };
    const dice = { roll, opener: SELF, sides, parts: [SELF, ALICE, BOB].sort() };
    emit('group:event', { kind: 'calldice', ...base, dice: { ...dice, phase: 'open' } });
    setTimeout(() => {
      if (new URLSearchParams(location.search).has('dicevoid')) {
        emit('group:event', { kind: 'calldice', ...base, dice: { ...dice, phase: 'void', reason: 'noreveal', atFault: [BOB] } });
      } else {
        emit('group:event', { kind: 'calldice', ...base, dice: { ...dice, phase: 'result', value: 1 + Math.floor(Math.random() * sides), verified: true } });
      }
    }, 1500);
    return null;
  },
  SetDiceParticipation: () => null,
  StageInfo: (gid, room) => { [stageGid, stageRoom] = [gid, room]; return stageSnapshot(); },
  StageSetMode: (gid, room, callId, on) => {
    if (!roomThrows.stage && roomThrows.stage !== undefined && on) throw new Error('Сцена в этой комнате выключена');
    Object.assign(stageMock, { mode: on ? 'stage' : 'open', epoch: stageMock.epoch + 1, speakers: on ? stageMock.speakers : [], hands: [], without: on ? [DAVE] : [] });
    stageTell(gid, room, callId);
    return null;
  },
  StageGive: (gid, room, callId, peer) => {
    stageMock.speakers = [...new Set([...stageMock.speakers, peer])];
    stageMock.hands = stageMock.hands.filter((h) => h !== peer);
    stageMock.epoch += 1;
    stageTell(gid, room, callId);
    return null;
  },
  StageTake: (gid, room, callId, peer) => {
    stageMock.speakers = stageMock.speakers.filter((p) => p !== peer);
    stageMock.epoch += 1;
    stageTell(gid, room, callId);
    return null;
  },
  StageHand: (gid, room, callId, up) => { emit('group:event', { kind: 'callhand', groupId: gid, room, callId, from: SELF, up: !!up }); return null; },
  // MSG-AVA-1: the pose sets of the members of a group. The mock draws two faces (mouth closed, mouth open) for Bob and
  // Alice with a canvas; the set of this person is what the editor saved here. The real node judges every picture again.
  GroupAvatars: () => {
    const sets = [{ node: BOB, poses: [faceB64(false, 24), faceB64(true, 24), faceB64(true, 24, 1), '', '', ''] }, { node: ALICE, poses: [faceB64(false, 200), faceB64(true, 200), '', '', '', ''] },
      { node: CAROL, poses: [faceB64(false, 150), faceB64(true, 150), faceB64(true, 150, 1), '', '', ''] }, { node: DAVE, poses: [faceB64(false, 300), '', '', '', '', ''] }];
    if (ownPoses[0]) sets.push({ node: SELF, poses: ownPoses });
    return sets;
  },
  GroupAvatarPose: (gid, slot, img) => { ownPoses[slot] = img || ''; emit('group:event', { kind: 'avatar', groupId: gid }); return null; },
  SetRoomSwitch: (gid, room, name, allowed) => {
    roomThrows[name === 'throw' ? 'on' : name] = !!allowed;
    emit('group:event', { kind: 'callcfg', groupId: gid, room, callId: '', throws: name === 'throw' ? !!allowed : undefined, switches: { [name]: !!allowed } });
    return null;
  },
  SetRoomThrows: (gid, room, allowed) => { roomThrows.on = !!allowed; emit('group:event', { kind: 'callcfg', groupId: gid, room, callId: '', throws: !!allowed, switches: { throw: !!allowed } }); return null; },
  // MSG-KNOCK-1: the door of a closed room; with `?knock` Bob knocks a moment after the room starts
  StartDoorRoomCall: (gid, room) => {
    const callId = 'd1.mock_' + room;
    if (new URLSearchParams(location.search).has('knock')) {
      setTimeout(() => emit('group:event', { kind: 'calldoor', groupId: gid, room, callId, from: BOB, phase: 'knock' }), 1500);
    }
    return { room, callId, coordinator: SELF, from: SELF, startedAt: sec(Date.now()), members: [SELF] };
  },
  DoorWaiting: () => [],
  DoorAdmit: () => null,
  DoorDismiss: () => null,
  DoorKnockCancel: () => null,
  KeepRoomCallAlive: () => null,
  EndRoomCall: (gid, room) => { const ch = (spaceChans[gid] || []).find((x) => x.id === room); if (ch) delete ch.call; return null; },
  ChatMarkRead: (ref) => {
    if (ref.channel) { chanUnread[ref.channel] = 0; return null; }
    const c = chatOf(ref);
    if (c.unread) { c.unread = 0; logChanged(keyOf(ref)); }
    return null;
  },
});

// a file sent or posted lands in the log like any message
function logFile(k, author, metadata, name, where = {}) {
  const c = chatOf(k.startsWith('g:') ? { kind: 'group', id: k.slice(2) } : { kind: 'dm', id: k.slice(2) });
  const m = lmsg(k, { author, text: name, type: k.startsWith('d:') ? 4 : 0, metadata, ...where });
  c.msgs.push(m);
  logChanged(k, m);
}

// Bob writes a little after the preview opens: a new message in a chat that is not open
const BRIDGE = new URLSearchParams(location.search).get('bridge');
if (!BRIDGE) setTimeout(() => logArrived('d:' + BOB, lmsg('d:' + BOB, { author: BOB, text: 'Are you around? The wallet draft has a question for you' })), 12000);

// ?mock&bridge=<port>: chats from a real node instead (core-oss pkg/chatlogtest TestUIBridge serves
// two, Alice on 7601 and Bob on 7602); everything else stays mocked.
if (BRIDGE) {
  const base = 'http://127.0.0.1:' + BRIDGE;
  const BRIDGED = ['GetMyID', 'GetMyPubKey', 'GetContacts', 'GetBlockedPeers', 'GetMessageRequests', 'AcceptMessageRequest',
    'DismissMessageRequest', 'DismissAllMessageRequests', 'BlockPeer', 'UnblockPeer', 'ListGroups', 'ListGroupMembers', 'GetGroupInvite', 'SetGroupRole',
    'ChatList', 'ChatHistory', 'ChatThread', 'ChatPins', 'ChatMessage', 'ChatSend', 'ChatSendVoice', 'ChatVoiceClip', 'ChatEdit', 'ChatDelete', 'ChatReact', 'ChatPin', 'ChatPollSend', 'ChatPollVote', 'ChatPollClose', 'ChatForward', 'ChatMarkRead',
    'ChatChannels', 'ChatChannelSave', 'ChatChannelRemove', 'StartRoomCall', 'KeepRoomCallAlive', 'EndRoomCall',
    // calls: the page's WebRTC loopback talks to the node's own media bridge
    'InviteToCall', 'DeclineCall', 'CallTag', 'JoinRoom', 'SubmitCallAnswer', 'LeaveRoom', 'GetCallRoster', 'GetCallSlots', 'GetStreamQualities', 'StartStream',
    'UpdateStreamQuality', 'StopScreenShare', 'WatchStream', 'UnwatchStream', 'SetUploadCapacity', 'SetVADState', 'SetMicMuted', 'SetCallBackdrop'];
  for (const name of BRIDGED) {
    impl[name] = async (...args) => {
      const r = await fetch(`${base}/call/${name}`, { method: 'POST', body: JSON.stringify(args) });
      const j = await r.json();
      if (j.error) throw new Error(j.error);
      return j.result;
    };
  }
  impl.ActiveGroupCall = () => null;
  impl.ListSavedMessages = () => [];
  new EventSource(base + '/events').onmessage = (e) => {
    const { name, data } = JSON.parse(e.data);
    runtimeImpl.EventsEmit(name, data);
  };
  console.info('[wails-mock] chats bridged to', base);
}

// handy in the console: __emit('group:event', {kind: 'call', groupId: 'grp_launch', title: 'EchoFog Launch', from: '...', callId: 'x', coordinator: '...'})
window.__emit = (name, data) => runtimeImpl.EventsEmit(name, data);
window.__ids = { SELF, ALICE, BOB, CAROL, DAVE };

window.go = {
  main: {
    App: new Proxy({}, {
      get(_, name) {
        if (impl[name]) return async (...a) => impl[name](...a);
        if (String(name).startsWith('List')) return async () => [];
        if (String(name).startsWith('Get')) return async () => ({});
        return async () => undefined;
      },
    }),
  },
};

// No permission prompts in the preview: synthetic mic, camera and screen.
const synthetic = (kind, toneHz = 0) => {
  if (kind === 'audio') {
    const ctx = new AudioContext();
    const dest = ctx.createMediaStreamDestination();
    if (toneHz) {
      // a shared screen's sound: a tone the viewers can measure
      const osc = ctx.createOscillator();
      osc.frequency.value = toneHz;
      const g = ctx.createGain();
      g.gain.value = 0.2;
      osc.connect(g).connect(dest);
      osc.start();
    }
    return dest.stream;
  }
  const c = document.createElement('canvas');
  c.width = 1280;
  c.height = 720;
  painter(c).set({ owner: SELF, kind: 'screen', title: 'my-screen.png' });
  return c.captureStream(30);
};
navigator.mediaDevices.getUserMedia = async (c) => (c.video ? synthetic('video') : synthetic('audio'));
// a shared screen comes with sound unless the URL has &nosound (as when "share audio" is not ticked)
navigator.mediaDevices.getDisplayMedia = async () => {
  const s = synthetic('video');
  if (!new URLSearchParams(location.search).has('nosound')) synthetic('audio', 440).getAudioTracks().forEach((t) => s.addTrack(t));
  return s;
};
callService.muteOutput = true; // keep the preview silent

if (new URLSearchParams(location.search).has('incoming')) {
  // ring once the app is logged in and listening
  const wait = setInterval(() => {
    if (!listeners.get('call:incoming')?.size) return;
    clearInterval(wait);
    setTimeout(() => emit('call:incoming', { callId: 'call_in', coordinator: ALICE, from: ALICE, timestamp: Date.now() }), 1500);
  }, 200);
}

if (new URLSearchParams(location.search).has('missed')) {
  // an invitation that waited at a relay too long: shown as missed, does not ring
  const wait = setInterval(() => {
    if (!listeners.get('call:missed')?.size) return;
    clearInterval(wait);
    setTimeout(() => emit('call:missed', { callId: 'call_old', coordinator: BOB, from: BOB, timestamp: Date.now() - 10 * min }), 1500);
  }, 200);
}


// ?mock&streamchannel: a model of a stream channel (video, chat by role, moderation) over the app.
// There is no core behind it; the screen exists only here, so a real build never has it.
if (new URLSearchParams(location.search).has('streamchannel')) {
  const roles = { viewer: { tone: 'neutral' }, booster: { tone: 'accent' }, moderator: { tone: 'info' }, owner: { tone: 'warn' } };
  const people = [
    { id: 'alice', name: 'Alice Moreau', role: 'owner', onStage: true },
    { id: 'bob', name: 'Bob Ivanov', role: 'moderator', onStage: true },
    { id: 'nina', name: 'Nina Park', role: 'booster' },
    { id: 'marco', name: 'Marco Rossi', role: 'viewer' },
    { id: 'tom', name: 'Tom Berg', role: 'viewer' },
    { id: 'eva', name: 'Eva Lind', role: 'booster' },
  ];
  const lines = [
    ['nina', 'Cool boss design, which game is this?'], ['marco', 'What graphics preset is it?'], ['bob', 'Please keep spoilers out of the chat'],
    ['alice', 'Phase 2, attempt 12. Wish me luck'], ['tom', 'How many attempts so far?'], ['eva', 'Two hours in, he is persistent'],
  ];
  const at = Date.now();
  const messages = lines.map(([from, text], i) => ({ from, text, at: at - (lines.length - i) * 40000 }));
  Promise.all([import('../components/call/StreamChannel.svelte'), import('../stores/chats.js'), import('svelte/store')]).then(async ([{ default: StreamChannel }, chatStore, { get }]) => {
    // the model sits where the chat does: the group's channels column stays at the left
    for (let i = 0; i < 40 && !get(chatStore.chats).some((c) => c.kind === 'group'); i++) await new Promise((r) => setTimeout(r, 100));
    const group = get(chatStore.chats).find((c) => c.kind === 'group');
    if (group) await chatStore.openChat(group.id);
    const host = document.createElement('div');
    host.style.cssText = 'position:fixed;top:0;right:0;bottom:0;left:0;z-index:9000';
    document.body.appendChild(host);
    const place = () => { const bar = document.querySelector('.chanbar'); host.style.left = bar ? Math.round(bar.getBoundingClientRect().right) + 'px' : '0'; };
    await new Promise((r) => setTimeout(r, 400));
    place();
    window.addEventListener('resize', place);
    const view = new StreamChannel({ target: host, props: { data: { title: 'Boss raid, phase 2 · attempt 12', channel: 'Game night', space: group ? group.name : '', host: 'Alice Moreau', viewers: 1248, roles, people, messages }, onClose: () => { window.removeEventListener('resize', place); view.$destroy(); host.remove(); } } });
  });
}

console.info('[wails-mock] fake Go core active');

// ?notice=update|no-domestic-entry|release-unavailable|no-cover|clock-skew: a notice of the protocol 2 runtime
// (the banner); ?errscreen=other-version|no-cover|free-quota-used: the full-screen error of a failed action.
for (const [flag, event, shape] of [
  ['notice', 'app:notice', (v) => ({ kind: v, text: '' })],
  ['errscreen', 'app:error-screen', (v) => ({ code: v, title: '', text: '' })],
]) {
  const v = new URLSearchParams(location.search).get(flag);
  if (v) {
    const wait = setInterval(() => {
      if (!listeners.get(event)?.size) return;
      clearInterval(wait);
      setTimeout(() => emit(event, shape(v)), 1200);
    }, 200);
  }
}

// ?twoclients: a second client in the call. Bob draws a stroke and sends a running comment now and then, so that the
// overlay can be seen without a core (the real path is the node's events; this is the screen's side of them).
if (new URLSearchParams(location.search).has('twoclients') && !PEER) {
  const comments = [['это был бой', 'shout'], ['ну наконец-то', 'joy'], ['тише, тише', 'whisper'], ['красота', 'love'], ['gg wp', '']];
  let n = 0;
  const bobInRoom = () => ({ groupId: GROUP, room: 'lounge', from: BOB, callId: 'call_room_demo' });
  setInterval(() => {
    const [text, tone] = comments[n++ % comments.length];
    emit('group:event', { kind: 'calldanmaku', ...bobInRoom(), danmaku: { text, tone } });
  }, 3200);
  setInterval(() => {
    const k = (n % 3) * 500;
    const points = Array.from({ length: 12 }, (_, i) => ({ t: i * 60, x: 800 + k + i * 160, y: 1600 + Math.round(Math.sin(i / 2) * 500) }));
    emit('group:event', { kind: 'callscrawl', ...bobInRoom(), scrawl: { color: personColor(BOB), width: 2, points } });
  }, 1700);
}
