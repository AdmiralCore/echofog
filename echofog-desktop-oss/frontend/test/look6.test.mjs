import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import look from '../src/lib/i18n/ns/look.js';

const src = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');

globalThis.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
const B = await import('../src/lib/bgfiles.js');
const Z = await import('../src/lib/stores/zones.js');

const MB = 1024 * 1024;

test('a video background: at most 200 MB, mp4 or webm only; the verdict says what is wrong', () => {
  assert.equal(B.MAX_VIDEO, 200 * MB);
  assert.equal(B.videoVerdict({ type: 'video/mp4', size: 10 * MB }), 'ok');
  assert.equal(B.videoVerdict({ type: 'video/webm', size: 200 * MB }), 'ok');
  assert.equal(B.videoVerdict({ type: 'video/mp4', size: 200 * MB + 1 }), 'size');
  assert.equal(B.videoVerdict({ type: 'video/quicktime', size: 1 }), 'format');
  assert.equal(B.videoVerdict({ type: 'video/x-matroska', size: 1 }), 'format');
  assert.equal(B.videoVerdict({ type: '', size: 1 }), 'format');
  assert.equal(B.videoVerdict({ type: 'image/png', size: 1 }), 'format');
  assert.equal(B.videoVerdict({ type: 'video/mp4', size: 0 }), 'format', 'an empty file');
  assert.equal(B.videoVerdict({ type: 'video/mp4', size: 300 * MB }, 400 * MB), 'ok');
});

test('the video plays only when it is seen and nothing else needs the machine: window shown, motion full, no call, layer on screen', () => {
  const ok = { hidden: false, level: 'full', inCall: false, visible: true };
  assert.equal(B.shouldPlay(ok), true);
  assert.equal(B.shouldPlay({ ...ok, hidden: true }), false);
  assert.equal(B.shouldPlay({ ...ok, inCall: true }), false);
  assert.equal(B.shouldPlay({ ...ok, visible: false }), false);
  assert.equal(B.shouldPlay({ ...ok, level: 'moderate' }), false);
  assert.equal(B.shouldPlay({ ...ok, level: 'off' }), false);
});

test('a window may carry a video: the type is kept with the file name, the layer has no colour of its own, the whole-window choice makes the panels see-through', () => {
  const v = Z.validZones({ zones: { all: { type: 'video', name: 'loop.mp4', dim: 40, blur: 0 }, chat: { type: 'color', name: 'x' } } });
  assert.deepEqual([v.zones.all.type, v.zones.all.name, v.zones.all.dim], ['video', 'loop.mp4', 40]);
  assert.equal(v.zones.chat.name, '');
  assert.deepEqual(Z.zoneStyle(v.zones.all), { bg: '', dim: 0.4, blur: 0, scale: 1 });
  assert.equal(Z.zonesView(v).attrs['data-userbg'], '');
});

test('the layer plays a muted looping video from the window store, stops by the rules and watches the window, with no frame loop of its own', () => {
  const s = src('lib/components/ThemeLayers.svelte');
  assert.match(s, /<video\b/);
  assert.match(s, /\bmuted\b/);
  assert.match(s, /\bloop\b/);
  assert.match(s, /playsinline/);
  assert.match(s, /shouldPlay/);
  assert.match(s, /visibilitychange/);
  assert.match(s, /IntersectionObserver/);
  assert.match(s, /isCallActive/);
  assert.match(s, /guard\.setWant\(play\)/); // the pause goes through the guard (videoguard.js, LOOK-VIDEO-1)
  assert.doesNotMatch(s, /requestAnimationFrame/);
});

test('the tab has the second button for a video, checks size and format before it keeps the file', () => {
  const t = src('lib/features/look/WindowsTab.svelte');
  assert.match(t, /accept="video\/mp4,video\/webm"/);
  assert.equal((t.match(/type="file"/g) || []).length, 2);
  assert.match(t, /setZoneVideo/);
  assert.doesNotMatch(t, /on:drop|dragover/);
  const z = src('lib/stores/zones.js');
  assert.match(z, /export async function setZoneVideo/);
  assert.match(z, /videoVerdict/);
  assert.match(z, /canPlayFile/);
  assert.match(src('lib/bgfiles.js'), /export function canPlayFile|export async function canPlayFile/);
});

test('the texts for the video have English and Russian', () => {
  for (const k of ['look.bg.video', 'look.bg.pickVideo', 'look.bg.state.video', 'look.bg.errorSize', 'look.bg.errorFormat', 'look.bg.errorPlay']) assert.ok(look.en[k] && look.ru[k], k);
  const used = new Set();
  for (const m of src('lib/features/look/WindowsTab.svelte').matchAll(/\$t\('(look\.[\w.]+)'/g)) if (!m[1].endsWith('.')) used.add(m[1]);
  for (const k of used) assert.ok(look.en[k] && look.ru[k], k);
});
