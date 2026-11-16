import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import settings from '../src/lib/i18n/ns/settings.js';

// The user's switches live in localStorage and Node has none: the stand-in goes in before the imports.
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

const node = {};

test('reduced motion gives every transition a duration of zero', () => {
  reset();
  assert.ok(M.fadeUp(node, {}).duration > 0);
  assert.ok(M.pop(node, {}).duration > 0);
  assert.ok(M.slideX(node, {}).duration > 0);
  for (const how of ['system', 'user switch', 'mode off']) {
    reset();
    if (how === 'system') M.systemReduced.set(true);
    if (how === 'user switch') F.reduceMotionPref.set(true);
    if (how === 'mode off') M.animationMode.set('off');
    assert.equal(M.get(M.reduced), true, how);
    assert.equal(M.fadeUp(node, {}).duration, 0, how);
    assert.equal(M.pop(node, {}).duration, 0, how);
    assert.equal(M.slideX(node, {}).duration, 0, how);
  }
  reset();
});

test('the old switch and the three modes are one setting', () => {
  reset();
  M.animationMode.set('off');
  assert.equal(M.get(F.reduceMotionPref), true, 'mode off turns the old switch on');
  M.animationMode.set('moderate');
  assert.equal(M.get(F.reduceMotionPref), false);
  F.reduceMotionPref.set(true);
  assert.equal(M.get(M.animationMode), 'off', 'the old switch is mode off');
  F.reduceMotionPref.set(false);
  assert.equal(M.get(M.animationMode), 'full');
  assert.equal(storage.get('echofog.motion'), 'full');
  M.animationMode.set('whatever');
  assert.equal(M.get(M.animationMode), 'full', 'an unknown mode is the full one');
  reset();
});

test('the moderate mode has no springs and no wow, and still moves a little', () => {
  reset();
  assert.equal(M.get(M.level), 'full');
  assert.equal(M.get(M.wow), true);
  assert.equal(M.sendPlan().spring, true);
  M.animationMode.set('moderate');
  assert.equal(M.get(M.level), 'moderate');
  assert.equal(M.get(M.wow), false);
  const p = M.sendPlan();
  assert.equal(p.spring, false);
  assert.equal(p.kind, 'fade');
  assert.ok(M.fadeUp(node, {}).duration > 0, 'a short shift stays');
  assert.equal(M.pop(node, { spring: true }).duration > 0, true);
  M.animationMode.set('off');
  assert.equal(M.get(M.level), 'off');
  assert.equal(M.sendPlan(), null);
  reset();
});

test('the switch writes data-motion on the root element', () => {
  reset();
  const root = { dataset: {} };
  const stop = M.installMotion(root);
  assert.equal(root.dataset.motion, 'full');
  M.animationMode.set('off');
  assert.equal(root.dataset.motion, 'reduced');
  M.animationMode.set('moderate');
  assert.equal(root.dataset.motion, 'moderate');
  M.animationMode.set('full');
  M.systemReduced.set(true);
  assert.equal(root.dataset.motion, 'reduced', 'the system setting counts too');
  stop();
  M.animationMode.set('moderate');
  assert.equal(root.dataset.motion, 'reduced', 'a stopped install writes nothing more');
  reset();
});

const msg = (id, mine = false) => ({ id, mine });

test('only a message that appeared now moves: not the first open, not an older page, not a hidden window', () => {
  reset();
  const known = new Set(['a', 'b']);
  const now = [msg('a'), msg('b'), msg('c'), msg('d', true)];
  // the first open of a chat: nothing was shown before
  assert.equal(M.enterPlan({ known: null, msgs: now }).size, 0);
  // an older page put in front
  assert.equal(M.enterPlan({ known, msgs: [msg('z'), msg('y'), ...now], prepending: true }).size, 0);
  // a window nobody looks at
  assert.equal(M.enterPlan({ known, msgs: now, visible: false }).size, 0);
  // new messages at the end do
  const plan = M.enterPlan({ known, msgs: now });
  assert.deepEqual([...plan.keys()], ['c', 'd']);
  assert.equal(plan.get('c').kind, 'in');
  assert.equal(plan.get('d').kind, 'send');
  // what is known already does not move again
  assert.equal(M.enterPlan({ known: new Set(['a', 'b', 'c', 'd']), msgs: now }).size, 0);
});

test('a batch after a reconnect is not an animation: more than five at once stay still', () => {
  reset();
  const known = new Set(['a']);
  const many = [msg('a'), ...['1', '2', '3', '4', '5', '6'].map((i) => msg(i))];
  assert.equal(M.enterPlan({ known, msgs: many }).size, 0);
  const five = [msg('a'), ...['1', '2', '3', '4', '5'].map((i) => msg(i))];
  const plan = M.enterPlan({ known, msgs: five });
  assert.equal(plan.size, 5);
  // one after another, 30 ms apart
  assert.deepEqual([...plan.values()].map((p) => p.delay), [0, 30, 60, 90, 120]);
});

test('reduced motion and the off mode give no plan at all, moderate gives short ones', () => {
  const known = new Set(['a']);
  const msgs = [msg('a'), msg('b'), msg('c', true)];
  reset();
  M.animationMode.set('off');
  assert.equal(M.enterPlan({ known, msgs }).size, 0);
  reset();
  M.systemReduced.set(true);
  assert.equal(M.enterPlan({ known, msgs }).size, 0);
  reset();
  M.animationMode.set('moderate');
  const plan = M.enterPlan({ known, msgs });
  assert.equal(plan.get('c').kind, 'fade', 'my message fades in without the spring');
  assert.equal(plan.get('b').kind, 'in');
  reset();
});

test('the unread count below grows only for new messages of others while away from the end', () => {
  assert.equal(M.unseenBelow({ atBottom: true, added: [msg('x')], current: 3 }), 0);
  assert.equal(M.unseenBelow({ atBottom: false, added: [msg('x'), msg('y', true)], current: 3 }), 4, 'my own do not count');
  assert.equal(M.unseenBelow({ atBottom: false, added: [], current: 3 }), 3);
});

const rect = (left, top, width = 100, height = 40) => ({ left, top, width, height, right: left + width, bottom: top + height });
const within = { getBoundingClientRect: () => rect(0, 0, 400, 300) };

test('a list moves its neighbours only where they are in view, and not when motion is reduced', () => {
  reset();
  const near = M.flipList(node, { from: rect(0, 100), to: rect(0, 60) }, { within });
  assert.ok(near.duration > 0);
  assert.match(near.css(0.5, 0.5), /translate\(0px, -?\d+(\.\d+)?px\)/);
  // a row that is outside the window before and after: nothing to see, no animation
  const far = M.flipList(node, { from: rect(0, 900), to: rect(0, 860) }, { within });
  assert.equal(far.duration, 0);
  // a row that did not move
  assert.equal(M.flipList(node, { from: rect(0, 100), to: rect(0, 100) }, { within }).duration, 0);
  M.animationMode.set('off');
  assert.equal(M.flipList(node, { from: rect(0, 100), to: rect(0, 60) }, { within }).duration, 0);
  reset();
});

test('the durations come from the tokens of the stylesheet', () => {
  assert.equal(M.parseMs('200ms'), 200);
  assert.equal(M.parseMs('0.28s'), 280);
  assert.equal(M.parseMs(' 420ms '), 420);
  assert.equal(M.parseMs('nonsense', 77), 77);
  const css = readFileSync(new URL('../src/app.css', import.meta.url), 'utf8');
  for (const [name, ms] of Object.entries({ '--dur-instant': 90, '--dur-fast': 140, '--dur': 200, '--dur-slow': 280, '--dur-hero': 420 })) {
    const m = new RegExp(`${name}:\\s*(\\d+)ms`).exec(css);
    assert.ok(m, `${name} is not set in app.css`);
    assert.equal(Number(m[1]), ms, name);
    assert.equal(M.DUR_FALLBACK[name], ms, `${name}: the fallback differs from the stylesheet`);
  }
  for (const name of ['--ease-out', '--ease-in', '--ease-inout', '--spring']) assert.ok(css.includes(`${name}:`), `${name} is missing`);
  assert.match(css, /@supports\s*\(transition-timing-function:\s*linear\(/, 'the spring has a fallback for a webview without linear()');
  assert.match(css, /\[data-motion=["']reduced["']\]/, 'the user switch reaches the stylesheet');
});

test('the old token names stay', () => {
  const css = readFileSync(new URL('../src/app.css', import.meta.url), 'utf8');
  for (const name of ['--dur-fast', '--dur', '--dur-slow', '--ease']) assert.ok(new RegExp(`${name}:`).test(css), name);
});

// a guard: the motion of this part is written with tokens, never with a number of milliseconds
test('the new motion blocks hold no bare milliseconds', () => {
  const chat = readFileSync(new URL('../src/lib/features/chat/chat.css', import.meta.url), 'utf8');
  const blocks = [...chat.matchAll(/\/\* motion-1a \*\/([\s\S]*?)\/\* end motion-1a \*\//g)].map((m) => m[1]);
  assert.ok(blocks.length >= 1, 'the motion blocks are marked');
  for (const b of blocks) {
    // a zero is no magic number (the default delay of the entrance)
    const bare = (b.replace(/var\(--[a-z-]+\)/g, '').match(/\b\d+(\.\d+)?m?s\b/g) || []).filter((x) => !/^0(\.0+)?m?s$/.test(x));
    assert.deepEqual(bare, [], `bare time in the motion block: ${bare}`);
  }
});

const MODE_KEYS = ['title', 'hint', 'full', 'moderate', 'off'];

test('the animation setting has English and Russian text, neutral in Russian', () => {
  for (const lang of ['en', 'ru']) {
    for (const k of MODE_KEYS) {
      const v = settings[lang][`settings.motionMode.${k}`];
      assert.ok(v && v.trim(), `settings.motionMode.${k} is missing in ${lang}`);
    }
  }
  const past = /(?:^|[\s,.(])[а-яё]+(?:ал|ала|ило|ил|ила|ел|ела|ыл|ыла|ул|ула)(?=[\s,.!?)]|$)/i;
  for (const k of MODE_KEYS) assert.ok(!past.test(settings.ru[`settings.motionMode.${k}`]), k);
});

test('a deleted message is found once, and its neighbours that move in view slide', () => {
  reset();
  const prev = new Map([['a', false], ['b', false], ['c', true]]);
  assert.deepEqual(M.deletedNow(prev, [{ id: 'a', deleted: false }, { id: 'b', deleted: true }, { id: 'c', deleted: true }, { id: 'n', deleted: true }]), ['b']);
  const view = { top: 0, bottom: 300 };
  const before = new Map([['a', rect(0, 100)], ['b', rect(0, 140)], ['c', rect(0, 180)], ['far', rect(0, 900)], ['still', rect(0, 20)]]);
  const after = new Map([['a', rect(0, 100)], ['b', rect(0, 140)], ['c', rect(0, 160)], ['far', rect(0, 880)], ['still', rect(0, 20)]]);
  const plan = M.planFlip(before, after, view);
  assert.deepEqual(plan, [{ id: 'c', dx: 0, dy: 20 }], 'only the neighbour in view that moved');
  // never more than twenty rows
  const many = new Map(); const moved = new Map();
  for (let i = 0; i < 60; i++) { many.set('r' + i, rect(0, i * 4)); moved.set('r' + i, rect(0, i * 4 - 10)); }
  assert.ok(M.planFlip(many, moved, { top: -100, bottom: 400 }).length <= M.FLIP_MAX);
  M.animationMode.set('off');
  assert.deepEqual(M.planFlip(before, after, view), []);
  reset();
});

test('the button "down" has English and Russian text, with a count', async () => {
  const chats = (await import('../src/lib/i18n/ns/chats.js')).default;
  for (const lang of ['en', 'ru']) {
    assert.ok(chats[lang]['chats.jumpDown'], lang);
    assert.ok(chats[lang]['chats.jumpDownN'] && typeof chats[lang]['chats.jumpDownN'] === 'object', lang);
  }
});

// the sources: the entrance is decided in one place and read once; nothing in the feed animates every bubble
test('a bubble does not animate whenever it is drawn, and the old entrance is gone', () => {
  const css = readFileSync(new URL('../src/lib/features/chat/chat.css', import.meta.url), 'utf8');
  assert.ok(!/\.chat-screen \.msg \{[^}]*animation:/.test(css.replace(/\n/g, ' ')), 'the base style of a bubble has no animation');
  const bubble = readFileSync(new URL('../src/lib/features/chat/MessageBubble.svelte', import.meta.url), 'utf8');
  assert.match(bubble, /const enterKind = enter \? enter\.kind : ''/, 'the entrance is read once');
  const list = readFileSync(new URL('../src/lib/features/chat/MessageList.svelte', import.meta.url), 'utf8');
  assert.match(list, /enterPlan\(\{ known: k, msgs: list, prepending: !!prepending, visible \}\)/);
});
