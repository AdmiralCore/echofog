import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// LOOK-VIDEO-1: the background video stood still and did not move again. Causes found in ThemeLayers.svelte:
//  1. `$: if (vid) { if (play) vid.play() ... }` runs only when `vid` or `play` change: a play() that was refused (or cut by a
//     pause) is never asked again, and a video that a browser paused by itself (media held in the background by the web view,
//     a stall, the end of a loop) is not woken;
//  2. `$: pull(z && z.type, $bgVersion)` runs when `z` is touched, not when the type changes: a slider of dim or blur, the switch
//     of the animations, a change of another window's background made the layer take a new blob: address, the video element
//     loaded it and stood paused (no autoplay), and nothing played it;
//  3. the old blob: address was revoked in the same turn as the new one was set, while the element still held it;
//  4. nothing watched the playhead: a stall longer than 3 s while the video should play was not healed.
// The rules of pause and resume are one pure function (videoStep) and a small guard around a real video element.

globalThis.localStorage = { getItem: () => null, setItem() {}, removeItem() {} };
const G = await import('../src/lib/videoguard.js');
const src = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');

const S0 = G.videoStart();
const at = (now, over = {}) => ({ now, want: true, paused: false, ended: false, currentTime: 0, ...over });

// ---- the pure function ------------------------------------------------------------------------------------------------
test('videoStep: when nothing allows the video it is paused; when it is paused already nothing is done', () => {
  const a = G.videoStep(S0, at(1000, { want: false, paused: false }));
  assert.equal(a.act, 'pause');
  const b = G.videoStep(a.s, at(1100, { want: false, paused: true }));
  assert.equal(b.act, 'none');
});

test('videoStep: it goes on after every pause as soon as the conditions allow (window hidden, off screen, a call, motion not full)', () => {
  let r = G.videoStep(S0, at(1000, { want: true, paused: false, currentTime: 1 }));
  assert.equal(r.act, 'none');
  let base = 0;
  for (const reason of ['hidden', 'off screen', 'call', 'motion']) {
    base += 20000;
    r = G.videoStep(r.s, at(base + 2000, { want: false, paused: false, currentTime: 2 }));
    assert.equal(r.act, 'pause', reason);
    r = G.videoStep(r.s, at(base + 5000, { want: false, paused: true, currentTime: 2 }));
    assert.equal(r.act, 'none', reason);
    r = G.videoStep(r.s, at(base + 9000, { want: true, paused: true, currentTime: 2 }));
    assert.equal(r.act, 'play', `${reason}: resumes`);
    r = G.videoStep(r.s, { ...at(base + 9010, { want: true, paused: false, currentTime: 2 }), event: 'played' });
  }
});

test('videoStep: a refused play() is asked again, with a back-off (0.5, 1, 2, 4, 8 s, then 8 s), and a success starts over', () => {
  let r = G.videoStep(S0, at(0, { paused: true }));
  assert.equal(r.act, 'play');
  const waits = [];
  let now = 0;
  for (let i = 0; i < 7; i++) {
    r = G.videoStep(r.s, { ...at(now, { paused: true }), event: 'rejected' });
    const nextTry = r.s.nextTry;
    waits.push(nextTry - now);
    r = G.videoStep(r.s, at(nextTry - 1, { paused: true }));
    assert.equal(r.act, 'none', 'not before the back-off is over');
    now = nextTry;
    r = G.videoStep(r.s, at(now, { paused: true }));
    assert.equal(r.act, 'play');
  }
  assert.deepEqual(waits, [500, 1000, 2000, 4000, 8000, 8000, 8000]);
  r = G.videoStep(r.s, { ...at(now + 10, { paused: false, currentTime: 1 }), event: 'played' });
  r = G.videoStep(r.s, at(now + 20, { paused: true }));
  r = G.videoStep(r.s, { ...at(now + 20, { paused: true }), event: 'rejected' });
  assert.equal(r.s.nextTry - (now + 20), 500, 'after a success the back-off starts from 0.5 s');
});

test('videoStep: play() is not asked more often than every 250 ms (a browser that pauses at once cannot make a loop)', () => {
  let r = G.videoStep(S0, at(1000, { paused: true }));
  assert.equal(r.act, 'play');
  r = G.videoStep(r.s, at(1100, { paused: true }));
  assert.equal(r.act, 'none');
  r = G.videoStep(r.s, at(1260, { paused: true }));
  assert.equal(r.act, 'play');
});

test('videoStep: the end of a loop (the event "ended", or a video that stands at its end) starts again from the beginning', () => {
  const r = G.videoStep(S0, { ...at(1000, { paused: true, ended: true, currentTime: 9.9 }), event: 'ended' });
  assert.equal(r.act, 'rewind-play');
  const q = G.videoStep(S0, at(1000, { paused: true, ended: true, currentTime: 9.9 }));
  assert.equal(q.act, 'rewind-play');
});

test('videoStep: a stall of more than 3 s while it should play restarts it from the current place; progress resets the clock', () => {
  let r = G.videoStep(S0, at(0, { currentTime: 5 }));
  assert.equal(r.act, 'none');
  r = G.videoStep(r.s, at(2900, { currentTime: 5 }));
  assert.equal(r.act, 'none', 'not yet');
  r = G.videoStep(r.s, at(3100, { currentTime: 5 }));
  assert.equal(r.act, 'restart');
  r = G.videoStep(r.s, at(3200, { currentTime: 5 }));
  assert.equal(r.act, 'none', 'one restart, then the clock starts over');
  r = G.videoStep(r.s, at(3300, { currentTime: 5.1 }));
  r = G.videoStep(r.s, at(6200, { currentTime: 5.1 }));
  assert.equal(r.act, 'none', 'it moved at 3300: 2.9 s since');
  r = G.videoStep(r.s, at(6400, { currentTime: 5.1 }));
  assert.equal(r.act, 'restart');
});

test('videoStep: no stall is counted while nothing allows the video, or while it is paused on purpose', () => {
  let r = G.videoStep(S0, at(0, { want: false, paused: true, currentTime: 5 }));
  r = G.videoStep(r.s, at(20000, { want: true, paused: false, currentTime: 5 }));
  assert.equal(r.act, 'none', 'the clock starts when the video is allowed');
});

// ---- the guard around a video element ---------------------------------------------------------------------------------
function fakeVideo() {
  const ls = {};
  const v = {
    paused: true, ended: false, currentTime: 0, plays: 0, loads: 0, pauses: 0, rejectNext: 0,
    addEventListener(n, f) { (ls[n] ||= new Set()).add(f); },
    removeEventListener(n, f) { ls[n]?.delete(f); },
    play() { v.plays++; if (v.rejectNext > 0) { v.rejectNext--; return Promise.reject(new Error('NotAllowedError')); } v.paused = false; return Promise.resolve(); },
    pause() { v.pauses++; v.paused = true; },
    load() { v.loads++; v.paused = true; v.currentTime = 0; },
    fire(n) { for (const f of [...(ls[n] || [])]) f({ type: n }); },
    count() { return Object.values(ls).reduce((a, s) => a + s.size, 0); },
  };
  return v;
}
function fakeClock() {
  const c = { t: 0, timers: [], now: () => c.t, setInterval: (f, ms) => { const id = c.timers.length; c.timers.push({ f, ms, on: true }); return id; }, clearInterval: (id) => { c.timers[id].on = false; },
    advance(ms) { const end = c.t + ms; while (c.t < end) { c.t += 100; for (const x of c.timers) if (x.on && c.t % x.ms === 0) x.f(); } } };
  return c;
}
const settle = async () => { for (let i = 0; i < 5; i++) await Promise.resolve(); };

test('guard: plays when it is told to, pauses when it is told not to, and goes on after the pause', async () => {
  const v = fakeVideo(); const c = fakeClock();
  const g = G.createVideoGuard(v, c);
  g.setWant(true); await settle();
  assert.equal(v.paused, false);
  g.setWant(false);
  assert.equal(v.paused, true);
  g.setWant(true); await settle();
  assert.equal(v.paused, false, 'after a pause');
  g.destroy();
});

test('guard: a refused play() is repeated by the timer until it works', async () => {
  const v = fakeVideo(); const c = fakeClock();
  v.rejectNext = 3;
  const g = G.createVideoGuard(v, c);
  g.setWant(true); await settle();
  assert.equal(v.paused, true);
  for (let i = 0; i < 12; i++) { c.advance(500); await settle(); }
  assert.equal(v.paused, false);
  assert.equal(v.plays, 4);
  g.destroy();
});

test('guard: a video that the browser paused by itself is woken (pause, stalled, suspend and waiting do not leave it paused)', async () => {
  for (const ev of ['pause', 'stalled', 'suspend', 'waiting']) {
    const v = fakeVideo(); const c = fakeClock();
    const g = G.createVideoGuard(v, c);
    g.setWant(true); await settle();
    c.advance(300);
    v.paused = true; // the web view held the media
    v.fire(ev); await settle();
    assert.equal(v.paused, false, ev); // by the event itself, not by the timer
    g.destroy();
  }
});

test('guard: "ended" starts again from the beginning', async () => {
  const v = fakeVideo(); const c = fakeClock();
  const g = G.createVideoGuard(v, c);
  g.setWant(true); await settle();
  v.paused = true; v.ended = true; v.currentTime = 9.9;
  v.fire('ended'); await settle();
  assert.equal(v.currentTime, 0);
  assert.equal(v.paused, false);
  g.destroy();
});

test('guard: a new file (the source changed) is played when it can, even though the element was paused by the load', async () => {
  const v = fakeVideo(); const c = fakeClock();
  const g = G.createVideoGuard(v, c);
  g.setWant(true); await settle();
  v.paused = true; // the element loads the new address and stands
  g.sourceChanged();
  v.fire('loadeddata'); await settle();
  assert.equal(v.paused, false, 'by the event, not by the timer');
  g.destroy();
});

test('guard: a stall of more than 3 s is healed by a reload that goes back to the place where it stood', async () => {
  const v = fakeVideo(); const c = fakeClock();
  const g = G.createVideoGuard(v, c);
  g.setWant(true); await settle();
  v.currentTime = 12.5; // frozen from now on
  c.advance(500);
  c.advance(4000); await settle();
  assert.equal(v.loads, 1, 'restarted once');
  v.currentTime = 0; // load() put it at the start
  v.fire('loadedmetadata'); await settle();
  assert.equal(v.currentTime, 12.5);
  c.advance(500); await settle();
  assert.equal(v.paused, false);
  g.destroy();
});

test('guard: nothing runs while it is not wanted, and destroy lets everything go (no timer, no listener)', async () => {
  const v = fakeVideo(); const c = fakeClock();
  const g = G.createVideoGuard(v, c);
  v.paused = true;
  c.advance(30000); await settle();
  assert.equal(v.plays, 0);
  assert.equal(v.loads, 0);
  g.setWant(true); await settle();
  g.destroy();
  assert.equal(v.count(), 0, 'listeners');
  assert.ok(c.timers.every((t) => !t.on), 'timer');
  v.paused = true;
  c.advance(30000); await settle();
  assert.equal(v.paused, true, 'a destroyed guard does nothing');
});

// ---- the component ------------------------------------------------------------------------------------------------------
test('ThemeLayers: the guard is wired (play and pause go through it, the source change tells it, destroy lets it go)', () => {
  const s = src('lib/components/ThemeLayers.svelte');
  assert.match(s, /import \{ createVideoGuard \} from '\.\.\/videoguard\.js'/);
  assert.match(s, /\$: watchVideo\(vid\)/);
  assert.match(s, /createVideoGuard\(el\)/);
  assert.match(s, /\$: if \(guard\) guard\.setWant\(play\)/);
  assert.match(s, /guard\.sourceChanged\(\)/);
  assert.match(s, /onDestroy\(\(\) => \{[\s\S]*guard\.destroy\(\)/);
  assert.doesNotMatch(s, /vid\.play\(\)/, 'no bare play() that is not asked again');
});

test('ThemeLayers: a new blob: address is taken only when the type or the version of the files changes, not whenever the zone is touched', () => {
  const s = src('lib/components/ThemeLayers.svelte');
  assert.doesNotMatch(s, /\$: pull\(z && z\.type, \$bgVersion\)/);
  assert.match(s, /\$: bgKey = [^;]*\$bgVersion[^;]*;/);
  assert.match(s, /\$: pull\(bgKey\)/);
});

test('ThemeLayers: the old address is let go after the element has the new one, not in the same turn', () => {
  const s = src('lib/components/ThemeLayers.svelte');
  const fn = /async function pull\([^)]*\) \{[\s\S]*?\n  \}/.exec(s)[0];
  assert.doesNotMatch(fn, /\bdrop\(\);\s*\n\s*if \(blob\)/, 'drop then create in one turn');
  assert.match(fn, /setTimeout\(\(\) => URL\.revokeObjectURL\(old\)/);
});
