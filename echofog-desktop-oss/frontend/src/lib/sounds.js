import { writable, get } from 'svelte/store';
import { SOUNDS } from './soundDefs.js';
import { soundOf, allowed, clickEventOf, CLICK_SOUNDS } from './soundMap.js';

// Interface sounds are synthesized: soft sine tones with gentle attacks and long, quiet tails,
// a little bell overtone and a warm low-pass. No files, nothing harsh. The notes live in soundDefs.js, the map of
// events to sounds in soundMap.js.

const KEY = 'echofog.sounds';

function load() {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) || '{}');
    return {
      enabled: v.enabled !== false,
      volume: typeof v.volume === 'number' ? Math.min(1, Math.max(0, v.volume)) : 0.6,
      clicks: v.clicks !== false, // the sounds of the interface itself: buttons, switches, tabs, windows
      ringtone: v.ringtone !== false, // the tune of an incoming call and the tone of an outgoing one
    };
  } catch (_) {
    return { enabled: true, volume: 0.6, clicks: true, ringtone: true };
  }
}

/** { enabled, volume 0..1, clicks, ringtone }, remembered between runs */
export const soundSettings = writable(load());
soundSettings.subscribe((v) => {
  try { localStorage.setItem(KEY, JSON.stringify(v)); } catch (_) { /* private mode */ }
});

let ctx = null;
const buffers = new Map();
let lastLoud = 0; // when the last sound other than a click played

function context() {
  if (!ctx) {
    const Ctx = window.AudioContext || window.webkitAudioContext;
    if (!Ctx) return null;
    ctx = new Ctx();
    try {
      const out = JSON.parse(localStorage.getItem('echofog.devices') || '{}').out;
      if (out && typeof ctx.setSinkId === 'function') ctx.setSinkId(out).catch(() => {});
    } catch (_) { /* no saved choice */ }
  }
  if (ctx.state === 'suspended') ctx.resume().catch(() => {});
  return ctx;
}

function voice(c, out, n) {
  const t0 = n.at;
  const attack = n.attack ?? 0.012;
  const end = t0 + n.dur;
  const partials = n.bell ? [[1, 1], [2, 0.18], [3, 0.05]] : [[1, 1]];
  for (const [mult, level] of partials) {
    const osc = c.createOscillator();
    osc.type = n.type || 'sine';
    osc.frequency.setValueAtTime(n.f * mult, t0);
    if (n.to) osc.frequency.exponentialRampToValueAtTime(n.to * mult, t0 + (n.glide || n.dur * 0.6));
    const g = c.createGain();
    const peak = n.gain * level;
    g.gain.setValueAtTime(0.0001, t0);
    g.gain.linearRampToValueAtTime(peak, t0 + attack);
    // overtones die first, like a struck bell
    g.gain.exponentialRampToValueAtTime(0.0001, mult === 1 ? end : t0 + n.dur / (mult * 1.5));
    osc.connect(g).connect(out);
    osc.start(t0);
    osc.stop(end + 0.05);
  }
}

function render(name) {
  const def = SOUNDS[name];
  const rate = 44100;
  const Offline = window.OfflineAudioContext || window.webkitOfflineAudioContext;
  if (!Offline) return Promise.resolve(null);
  const c = new Offline(1, Math.ceil(rate * (def.len + 0.1)), rate);
  const warm = c.createBiquadFilter();
  warm.type = 'lowpass';
  warm.frequency.value = 3800;
  warm.Q.value = 0.5;
  warm.connect(c.destination);
  def.notes.forEach((n) => voice(c, warm, n));
  return c.startRendering().catch(() => null);
}

/** The rendered sound, for checks and previews. */
export const renderSound = (name) => buffer(name);

function buffer(name) {
  if (!buffers.has(name)) buffers.set(name, render(name));
  return buffers.get(name);
}

/** Plays a named sound. quiet lowers it, e.g. while a call is running. */
export async function play(name, { quiet = false } = {}) {
  const s = get(soundSettings);
  if (!SOUNDS[name] || !allowed(name, s)) return;
  if (!CLICK_SOUNDS.includes(name)) lastLoud = Date.now();
  const c = context();
  const buf = await buffer(name);
  if (!c || !buf) return;
  const src = c.createBufferSource();
  src.buffer = buf;
  const gain = c.createGain();
  gain.gain.value = s.volume * (quiet ? 0.5 : 1);
  src.connect(gain).connect(c.destination);
  src.start();
}

/** Plays the sound of an event of the map (soundMap.js). */
export function playEvent(event, opts) {
  const name = soundOf(event);
  return name ? play(name, opts) : Promise.resolve();
}

/** Plays the tune of a call every few seconds until the returned function is called: 'call.incoming' or 'call.outgoing'. */
export function startRinging(event = 'call.incoming') {
  const every = event === 'call.outgoing' ? 3600 : 2600;
  playEvent(event);
  const timer = setInterval(() => playEvent(event), every);
  return () => clearInterval(timer);
}

/** Clicks on any enabled button make a small sound, unless the action plays its own. */
export function installClickSounds() {
  const handler = (e) => {
    const btn = e.target instanceof Element ? e.target.closest('button') : null;
    if (!btn || btn.disabled || btn.dataset.silent !== undefined) return;
    const at = Date.now();
    // the kind of click is read now: a switch is told by its state before the click
    const event = clickEventOf({
      role: btn.getAttribute('role') || '',
      checked: btn.getAttribute('aria-checked') || '',
      expanded: btn.getAttribute('aria-expanded') || '',
      haspopup: btn.getAttribute('aria-haspopup') || '',
      label: btn.getAttribute('aria-label') || btn.title || '',
      inTabs: !!btn.closest('[role="tablist"]'),
      inNav: !!btn.closest('nav'),
    });
    setTimeout(() => { if (lastLoud < at) playEvent(event); }, 40);
  };
  document.addEventListener('click', handler, true);
  return () => document.removeEventListener('click', handler, true);
}

/** Plays the interface sounds on this output device ('' = system default). */
export async function setSink(deviceId) {
  const c = context();
  if (c && typeof c.setSinkId === 'function') {
    try { await c.setSinkId(deviceId || ''); } catch (_) { /* the device is gone */ }
  }
}

/** Renders the sounds ahead, so the first one has no delay. */
export function preload() {
  Object.keys(SOUNDS).forEach((n) => { buffer(n); });
}
