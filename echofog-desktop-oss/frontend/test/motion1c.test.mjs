import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// MOTION-1c: calls and streams. The rules live in lib/motion.js (pure, tested here); the views only ask.
// The budget of the part: the interface motion must not cost a stream its frames, so only transform and
// opacity move, few things move at once, and the ring of a speaker never flashes more than three times a second.

const storage = new Map();
globalThis.localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};
const M = await import('../src/lib/motion.js');
const F = await import('../src/lib/stores/feed.js');

const reset = () => { M.systemReduced.set(false); M.animationMode.set('full'); F.reduceMotionPref.set(false); };
const modes = { full: () => reset(), moderate: () => { reset(); M.animationMode.set('moderate'); }, off: () => { reset(); M.animationMode.set('off'); } };
const node = { getBoundingClientRect: () => ({ left: 100, top: 100, width: 200, height: 100 }) };

// ---- tiles come and go --------------------------------------------------------------------------------------

test('a tile grows from 0.9 with a fade in the normal time, and shrinks away when its person leaves', () => {
  modes.full();
  const t = M.tileIn(node, {});
  assert.equal(t.duration, M.DUR('--dur'));
  assert.match(t.css(0, 1), /scale\(0\.9\)/);
  assert.match(t.css(0, 1), /opacity:0/);
  assert.match(t.css(1, 0), /scale\(1\)/);
  const o = M.tileOut(node, {});
  assert.ok(o.duration > 0 && o.duration <= t.duration, 'leaving is not slower than coming');
  assert.match(o.css(0, 1), /scale\(0\.9\)/);
  reset();
});

test('a tile that opens from a button grows from the centre of that button', () => {
  modes.full();
  const t = M.tileIn(node, { anchor: { left: 120, top: 300, width: 40, height: 20 } });
  assert.match(t.css(0.5, 0.5), /transform-origin:40px 210px/);
  assert.match(M.tileIn(node, {}).css(0.5, 0.5), /transform-origin:50% 50%/);
  reset();
});

test('the first people of a room do not move in; no motion in off, only a fade in moderate', () => {
  modes.full();
  assert.equal(M.tileIn(node, { on: false }).duration, 0);
  assert.equal(M.tileOut(node, { on: false }).duration, 0);
  modes.moderate();
  const t = M.tileIn(node, {});
  assert.ok(t.duration > 0);
  assert.match(t.css(0, 1), /scale\(1\)/, 'no growing in the moderate mode');
  modes.off();
  assert.equal(M.tileIn(node, {}).duration, 0);
  assert.equal(M.tileOut(node, {}).duration, 0);
  reset();
});

// ---- the ring follows the voice ----------------------------------------------------------------------------

test('the level is smoothed with a time constant of 60 ms: about two thirds of the way in 60 ms', () => {
  assert.equal(M.SMOOTH_MS, 60);
  assert.equal(M.smoothLevel(0, 1, 0), 0);
  const a = M.smoothLevel(0, 1, 60);
  assert.ok(a > 0.62 && a < 0.64, String(a));
  assert.ok(M.smoothLevel(0, 1, 600) > 0.99);
  assert.ok(M.smoothLevel(1, 0, 60) < 0.38 && M.smoothLevel(1, 0, 60) > 0.36, 'down as well as up');
  assert.equal(M.smoothLevel(0.5, 5, 1e6), 1, 'clamped');
  assert.equal(M.smoothLevel(0.5, -3, 1e6), 0);
  assert.equal(M.smoothLevel(undefined, 0.4, 1e6), 0.4);
});

test('the ring grows in thickness and brightness with the level, in whole steps', () => {
  const lo = M.ringOf(0.05);
  const hi = M.ringOf(1);
  assert.ok(lo.px >= 2 && hi.px <= 4 && hi.px > lo.px, `${lo.px} ${hi.px}`);
  assert.ok(lo.alpha >= 0.5 && hi.alpha <= 1 && hi.alpha > lo.alpha);
  let prev = M.ringOf(0);
  for (let l = 0; l <= 1.0001; l += 0.01) {
    const r = M.ringOf(l);
    assert.ok(r.px >= prev.px && r.alpha >= prev.alpha, 'never goes down as the voice goes up');
    assert.ok(Number.isInteger(r.px));
    prev = r;
  }
  assert.deepEqual(M.ringOf(-1), M.ringOf(0));
  assert.deepEqual(M.ringOf(9), M.ringOf(1));
});

test('the ring never switches on and off more than three times a second', () => {
  assert.ok(M.RING_HOLD * 3 >= 1000, 'three full flashes need at least a second');
  // a voice that flickers every sample (100 ms) around the threshold
  let st = { on: false, at: -1e9 };
  const flips = [];
  for (let now = 0; now < 5000; now += 100) {
    const next = M.gateRing(st, now % 200 === 0, now);
    if (next.on !== st.on) flips.push(now);
    st = next;
  }
  for (let i = 1; i < flips.length; i++) assert.ok(flips[i] - flips[i - 1] >= M.RING_HOLD, `flips ${flips[i - 1]} and ${flips[i]}`);
  const perSecond = Math.max(...Array.from({ length: 5 }, (_, s) => flips.filter((t) => t >= s * 1000 && t < (s + 1) * 1000).length));
  assert.ok(perSecond <= 6, `${perSecond} flips in a second (three on-off cycles at most)`);
});

test('the ring switches on at once for the first word and holds for a moment after the last', () => {
  let st = { on: false, at: -1e9 };
  st = M.gateRing(st, true, 1000);
  assert.equal(st.on, true, 'on at once');
  assert.equal(M.gateRing(st, false, 1100).on, true, 'held');
  assert.equal(M.gateRing(st, false, 1000 + M.RING_HOLD).on, false, 'off after the hold');
  assert.equal(M.gateRing({ on: false, at: 1000 }, true, 1100).on, false, 'on again only after the hold');
});

// ---- the guard: tokens, not milliseconds --------------------------------------------------------------------

const read = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');
const FILES = [
  'lib/components/call/CallStage.svelte', 'lib/components/call/StreamTile.svelte', 'lib/components/call/ParticipantTile.svelte',
  'lib/components/call/CallControls.svelte', 'lib/components/call/ToggleIcon.svelte', 'lib/components/ui/CallOverlay.svelte',
];

test('the views of the call ask the tokens and motion.js: no number of milliseconds in a transition', () => {
  for (const f of FILES) {
    for (const line of read(f).split('\n')) {
      if (!/\b(transition|in|out|animate):/.test(line) && !/\bduration\s*:/.test(line)) continue;
      assert.doesNotMatch(line, /\bduration\s*:\s*\d/, `${f}: ${line.trim()}`);
      assert.doesNotMatch(line, /\bdelay\s*:\s*[1-9]/, `${f}: ${line.trim()}`);
    }
  }
});

test('the blocks of motion-1c use tokens, not milliseconds; the pulses are slow', () => {
  const blocks = [];
  for (const f of ['app.css', 'lib/components/call/call-ui.css', ...FILES]) {
    let src = '';
    try { src = read(f); } catch (_) { continue; }
    for (const m of src.matchAll(/\/\* motion-1c \*\/([\s\S]*?)\/\* \/motion-1c \*\//g)) blocks.push([f, m[1]]);
  }
  assert.ok(blocks.length >= 4, `the blocks are marked (found ${blocks.length})`);
  for (const [f, css] of blocks) {
    const bare = css.replace(/var\([^)]*\)/g, '').match(/[\s,(:]\d*\.?\d+m?s\b/g);
    assert.equal(bare, null, `${f}: ${bare}`);
  }
  const app = read('app.css');
  const pulse = /--dur-pulse:\s*(\d+)ms/.exec(app);
  assert.ok(pulse && Number(pulse[1]) >= 1000, 'one pulse a second at the fastest: never more than three flashes a second');
});

test('the icons of the microphone, the camera and the screen cross out with a line that is drawn', () => {
  const icon = read('lib/components/call/ToggleIcon.svelte');
  assert.match(icon, /stroke-dashoffset/);
  assert.match(icon, /motion-1c/);
  const ctl = read('lib/components/call/CallControls.svelte');
  assert.match(ctl, /ToggleIcon/);
});

test('the incoming call pulses softly and the stream badge breathes: only opacity and transform, in tokens', () => {
  const ov = read('lib/components/ui/CallOverlay.svelte');
  assert.match(ov, /var\(--dur-pulse\)/);
  const tile = read('lib/components/call/StreamTile.svelte');
  assert.match(tile, /var\(--dur-pulse\)/);
  assert.doesNotMatch(tile, /animation:[^;]*\b1\.4s/);
  assert.doesNotMatch(ov, /animation:[^;]*\b1\.6s/);
});

test('the tiles of the stage come and go through motion.js and flip, the first drawing excepted', () => {
  const st = read('lib/components/call/CallStage.svelte');
  assert.match(st, /tileIn/);
  assert.match(st, /tileOut/);
  assert.match(st, /animate:rowMove/);
  const pt = read('lib/components/call/ParticipantTile.svelte');
  assert.match(pt, /ringOf|--lvl/);
});
