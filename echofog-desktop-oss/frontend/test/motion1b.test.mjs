import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import settings from '../src/lib/i18n/ns/settings.js';

// MOTION-1b: navigation and lists. The rules live in lib/motion.js (pure, tested here); the views only ask.

const storage = new Map();
globalThis.localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};
const M = await import('../src/lib/motion.js');
const F = await import('../src/lib/stores/feed.js');

const reset = () => {
  M.systemReduced.set(false);
  M.animationMode.set('full');
  F.reduceMotionPref.set(false);
};
const modes = { full: () => reset(), moderate: () => { reset(); M.animationMode.set('moderate'); }, off: () => { reset(); M.animationMode.set('off'); } };
const node = {};

// ---- reduced / off: nothing moves --------------------------------------------------------------------------

test('every transition of the navigation gives a duration of zero when motion is off', () => {
  modes.full();
  for (const f of [M.popOrigin, M.slideXOpen, M.slideXClose, M.stairs, M.toastOut]) {
    assert.ok(f(node, { index: 1 }).duration > 0, f.name);
  }
  for (const how of ['system', 'user switch', 'mode off']) {
    reset();
    if (how === 'system') M.systemReduced.set(true);
    if (how === 'user switch') F.reduceMotionPref.set(true);
    if (how === 'mode off') M.animationMode.set('off');
    for (const f of [M.popOrigin, M.slideXOpen, M.slideXClose, M.stairs, M.toastOut]) {
      assert.equal(f(node, { index: 1 }).duration, 0, `${f.name}, ${how}`);
      assert.equal(f(node, { index: 1 }).delay, 0, `${f.name} delay, ${how}`);
    }
    assert.equal(M.menuDelay(3), 0, how);
    assert.equal(M.badgePlan(0, 4), null, how);
    assert.equal(M.badgePlan(4, 0), null, how);
    assert.equal(M.switchPlan(2, 5), null, how);
    assert.equal(M.sliderPlan({ left: 0, top: 0, width: 10, height: 10 }, { left: 50, top: 0, width: 10, height: 10 }), null, how);
    assert.equal(M.shakePlan(), null, how);
    assert.equal(M.shimmer(), false, how);
  }
  reset();
});

// ---- the panels ---------------------------------------------------------------------------------------------

test('a side panel opens in the slow time and closes faster; what is under it is clickable at once', () => {
  modes.full();
  const open = M.slideXOpen(node, {});
  const close = M.slideXClose(node, {});
  assert.equal(open.duration, M.DUR('--dur-slow'));
  assert.ok(close.duration < open.duration, 'closing is faster than opening');
  assert.ok(close.duration >= M.DUR('--dur-fast') / 2);
  assert.match(open.css(0, 1), /translateX\(/);
  assert.match(close.css(0, 1), /translateX\(/);
  assert.doesNotMatch(open.css(0.5, 0.5), /(width|height|top|left)\s*:/, 'only transform and opacity');
  reset();
});

// ---- a window or a menu comes out of the place it was asked from -----------------------------------------------

test('a window grows from the point of the call: the origin is the centre of the anchor in the window', () => {
  const box = { left: 100, top: 50, width: 400, height: 300 };
  const anchor = { left: 120, top: 80, width: 40, height: 20 };
  assert.equal(M.originOf(anchor, box), '40px 40px');
  assert.equal(M.originOf(null, box), '50% 50%', 'no anchor: from the middle');
  assert.equal(M.originOf(anchor, null), '50% 50%');
});

test('popOrigin scales 0.96 -> 1 with a fade from the origin, no spring', () => {
  modes.full();
  const t = M.popOrigin(node, { origin: '10px 20px' });
  assert.match(t.css(0, 1), /scale\(0\.96\)/);
  assert.match(t.css(0, 1), /opacity:0/);
  assert.match(t.css(1, 0), /scale\(1\)/);
  assert.match(t.css(0.5, 0.5), /transform-origin:10px 20px/);
  assert.equal(t.duration, M.DUR('--dur'));
  reset();
});

test('menu items come in a ladder of 15 ms, eight steps at most; moderate has no ladder', () => {
  modes.full();
  assert.equal(M.MENU_STEP, 15);
  assert.equal(M.MENU_MAX, 8);
  assert.equal(M.menuDelay(0), 0);
  assert.equal(M.menuDelay(3), 45);
  assert.equal(M.menuDelay(8), 120);
  assert.equal(M.menuDelay(40), 120, 'not more than eight steps');
  modes.moderate();
  assert.equal(M.menuDelay(3), 0);
  reset();
});

// ---- the list of chats: the badge, the new row ----------------------------------------------------------------

test('the unread badge: pops in, bumps when the number grows, shrinks away when read', () => {
  modes.full();
  assert.equal(M.badgePlan(0, 1), 'pop');
  assert.equal(M.badgePlan(3, 4), 'bump');
  assert.equal(M.badgePlan(4, 4), null);
  assert.equal(M.badgePlan(4, 2), null, 'a smaller number is not a new thing');
  assert.equal(M.badgePlan(4, 0), 'shrink');
  assert.equal(M.badgePlan(0, 0), null);
  assert.equal(M.badgePlan(undefined, 2), 'pop');
  modes.moderate();
  assert.equal(M.badgePlan(0, 1), 'fade');
  assert.equal(M.badgePlan(3, 4), null, 'no bounce in the moderate mode');
  assert.equal(M.badgePlan(4, 0), 'fade');
  reset();
});

test('a row of the list only moves if it was or is in view, and not at the first drawing', () => {
  modes.full();
  const view = { top: 0, bottom: 400 };
  const before = new Map([['a', { top: 0, bottom: 50, left: 0 }], ['b', { top: 50, bottom: 100, left: 0 }], ['z', { top: 9000, bottom: 9050, left: 0 }]]);
  const after = new Map([['a', { top: 50, bottom: 100, left: 0 }], ['b', { top: 0, bottom: 50, left: 0 }], ['z', { top: 9050, bottom: 9100, left: 0 }]]);
  const plan = M.planFlip(before, after, view);
  assert.deepEqual(plan.map((p) => p.id).sort(), ['a', 'b'], 'the far row is left alone');
  assert.equal(M.FLIP_MAX, 20);
  reset();
});

// ---- changing the chat ---------------------------------------------------------------------------------------

test('changing the chat shifts 6 px in the direction of the list and fades in the fast time', () => {
  modes.full();
  const down = M.switchPlan(2, 5);
  const up = M.switchPlan(5, 2);
  assert.equal(down.dy, 6);
  assert.equal(up.dy, -6);
  assert.equal(down.fade, M.DUR('--dur-fast'));
  assert.equal(M.switchPlan(2, 2), null);
  assert.equal(M.switchPlan(-1, 3).dy, 0, 'from nothing: only the fade');
  assert.equal(M.switchPlan(null, 3).dy, 0);
  reset();
});

test('the old view is held for 150 ms; later a skeleton shows instead of an empty screen', () => {
  assert.equal(M.HOLD_MAX, 150);
  assert.equal(M.holdPlan(0), 'hold');
  assert.equal(M.holdPlan(150), 'hold');
  assert.equal(M.holdPlan(151), 'skeleton');
});

// ---- tabs, the rail: the indicator slides --------------------------------------------------------------------

test('the indicator of a tab or of the rail moves from the old place to the new one (FLIP)', () => {
  modes.full();
  const a = { left: 10, top: 0, width: 60, height: 30 };
  const b = { left: 90, top: 0, width: 100, height: 30 };
  const p = M.sliderPlan(a, b);
  assert.equal(p.dx, -80);
  assert.equal(p.dy, 0);
  assert.ok(Math.abs(p.sx - 0.6) < 1e-9);
  assert.equal(p.sy, 1);
  assert.equal(M.sliderPlan(a, a), null, 'nothing moved');
  assert.equal(M.sliderPlan(null, b), null, 'the first drawing: it is just there');
  reset();
});

// ---- toasts --------------------------------------------------------------------------------------------------

test('a toast leaves to the right on a swipe or a click: far enough, or fast enough', () => {
  assert.equal(M.swipeOut(100, 400), true);
  assert.equal(M.swipeOut(10, 400), false);
  assert.equal(M.swipeOut(40, 50), true, 'a short but fast flick');
  assert.equal(M.swipeOut(-120, 100), false, 'to the left it comes back');
  assert.equal(M.swipeOut(30, 1000), false);
});

test('the shake of a wrong password is two swings of 3 px and only where motion is allowed', () => {
  modes.full();
  const s = M.shakePlan();
  assert.equal(s.swings, 2);
  assert.equal(s.px, 3);
  modes.moderate();
  assert.ok(M.shakePlan(), 'a short shift is still allowed in the moderate mode');
  reset();
});

test('the shimmer of a skeleton runs only when motion is allowed', () => {
  modes.full();
  assert.equal(M.shimmer(), true);
  modes.moderate();
  assert.equal(M.shimmer(), true);
  modes.off();
  assert.equal(M.shimmer(), false);
  reset();
});

// ---- the guard: no bare milliseconds in what this part touches -----------------------------------------------

const read = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');
const FILES = [
  'lib/components/ui/Modal.svelte', 'lib/components/ui/Dialog.svelte', 'lib/components/ui/Menu.svelte', 'lib/components/ui/Popover.svelte',
  'lib/components/ui/Toast.svelte', 'lib/components/ui/Tabs.svelte', 'lib/components/ui/Pills.svelte', 'lib/components/ui/Skeleton.svelte',
  'lib/components/ErrorScreen.svelte', 'lib/components/OpenLink.svelte',
  'lib/features/chat/ThreadPanel.svelte', 'lib/features/chat/ThreadsList.svelte', 'lib/features/chat/ChatInfo.svelte', 'lib/features/chat/ContactProfile.svelte',
  'lib/features/chat/PanelHost.svelte', 'lib/features/chat/SpacesRail.svelte', 'lib/views/Chats.svelte', 'lib/views/Auth.svelte',
];

test('the views of the navigation ask the tokens and motion.js: no number of milliseconds in a transition', () => {
  for (const f of FILES) {
    const src = read(f);
    for (const line of src.split('\n')) {
      if (!/\b(transition|in|out|animate):/.test(line) && !/\bduration\s*:/.test(line)) continue;
      assert.doesNotMatch(line, /\bduration\s*:\s*\d/, `${f}: ${line.trim()}`);
      assert.doesNotMatch(line, /\bdelay\s*:\s*[1-9]/, `${f}: ${line.trim()}`);
    }
  }
});

test('the blocks of motion-1b in the stylesheets use tokens, not numbers of milliseconds', () => {
  const blocks = [];
  for (const f of ['app.css', 'lib/features/chat/chat.css', ...FILES]) {
    const src = read(f);
    for (const m of src.matchAll(/\/\* motion-1b \*\/([\s\S]*?)\/\* \/motion-1b \*\//g)) blocks.push([f, m[1]]);
  }
  assert.ok(blocks.length >= 5, `the blocks are marked (found ${blocks.length})`);
  for (const [f, css] of blocks) {
    const bare = css.replace(/var\([^)]*\)/g, '').match(/[\s,(:]\d*\.?\d+m?s\b/g);
    assert.equal(bare, null, `${f}: ${bare}`);
  }
});

test('every stylesheet block of motion-1b is switched off by the reduced mode', () => {
  const css = read('app.css');
  assert.match(css, /\[data-motion="reduced"\][\s\S]{0,400}animation/);
  const mine = read('app.css').match(/\/\* motion-1b \*\/[\s\S]*?\/\* \/motion-1b \*\//g) || [];
  assert.ok(mine.length >= 1);
  assert.match(mine.join('\n'), /\[data-motion="reduced"\]/, 'the shimmer, the shake, the pulse are named in the reduced rule');
});

// ---- the words -----------------------------------------------------------------------------------------------

test('the new setting texts of this part (if any) exist in both languages', () => {
  const keys = Object.keys(settings.en).filter((k) => k.startsWith('settings.motion1b'));
  for (const k of keys) assert.ok(settings.ru[k], k);
});
