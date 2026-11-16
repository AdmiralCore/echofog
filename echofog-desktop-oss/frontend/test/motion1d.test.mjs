import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import common from '../src/lib/i18n/ns/common.js';

// MOTION-1d: the small pleasures. Everything moves through the tokens of app.css and lib/motion.js; nothing here
// has a number of milliseconds of its own, and nothing moves when the person asks it not to.

const read = (p) => (existsSync(new URL('../src/' + p, import.meta.url)) ? readFileSync(new URL('../src/' + p, import.meta.url), 'utf8') : '');
const strip = (s) => s.replace(/\/\*[\s\S]*?\*\//g, '').replace(/<!--[\s\S]*?-->/g, '').replace(/^\s*\/\/.*$/gm, '');

const OWN = [
  'small-motion.css',
  'lib/components/ui/Toggle.svelte',
  'lib/components/ui/Checkbox.svelte',
  'lib/components/ui/CopyButton.svelte',
  'lib/components/ui/Button.svelte',
  'lib/copyflag.js',
];

test('the files of part 1d exist', () => {
  for (const f of OWN) assert.ok(read(f).length > 0, `${f} is missing`);
});

test('guard: no bare milliseconds or seconds in the files of part 1d', () => {
  for (const f of OWN) {
    const text = strip(read(f));
    const bare = [...text.matchAll(/(?<![\w.#-])(\d*\.?\d+)\s*(ms|s)\b/g)].map((m) => m[0]);
    assert.deepEqual(bare, [], `${f} has bare times: ${bare.join(', ')}`);
  }
  const theme = strip(read('lib/stores/theme.js'));
  assert.doesNotMatch(theme, /setTimeout\([^)]*,\s*\d+\)/, 'the theme timer reads the token, not a number');
});

test('the stylesheet of part 1d comes after app.css', () => {
  const main = read('main.js');
  assert.ok(main.indexOf("import './app.css'") >= 0 && main.indexOf("import './small-motion.css'") > main.indexOf("import './app.css'"));
});

test('a button presses to 0.97 in the instant duration and lets go with the spring', () => {
  const css = strip(read('small-motion.css'));
  assert.match(css, /button:active:not\(:disabled\)[^{]*\{[^}]*scale\(0\.97\)/);
  assert.match(css, /button:active:not\(:disabled\)[^{]*\{[^}]*var\(--dur-instant\)/);
  assert.match(css, /button:not\(:active\)[^{]*\{[^}]*var\(--spring\)/);
  const btn = strip(read('lib/components/ui/Button.svelte'));
  assert.doesNotMatch(btn, /:active:not\(:disabled\)\s*\{\s*transform:\s*none/, 'Button.svelte no longer cancels the press');
  assert.match(btn, /scale\(0\.97\)/);
  assert.match(btn, /var\(--spring\)/);
});

test('the switch moves its knob with the spring and its colour with the duration token', () => {
  const t = strip(read('lib/components/ui/Toggle.svelte'));
  assert.match(t, /\.knob\s*\{[^}]*transform var\(--dur-slow\) var\(--spring\)/);
  assert.match(t, /background var\(--dur\) var\(--ease\)/);
  const css = strip(read('small-motion.css'));
  assert.match(css, /input\[type="checkbox"\]\.switch::after\s*\{[^}]*var\(--spring\)/);
});

test('the tick of a checkbox is drawn by a line', () => {
  const c = strip(read('lib/components/ui/Checkbox.svelte'));
  assert.match(c, /stroke-dashoffset/);
  assert.match(c, /var\(--dur-fast\)/);
  assert.match(c, /pathLength|stroke-dasharray/);
});

test('copying turns the icon into a tick for 1.2 s and then back', async () => {
  const { createCopyFlag, COPIED_HOLD } = await import('../src/lib/copyflag.js');
  assert.equal(COPIED_HOLD, 1200);
  const timers = [];
  const flag = createCopyFlag({ schedule: (f, ms) => { timers.push({ f, ms }); return timers.length; }, cancel: () => {} });
  const seen = [];
  flag.subscribe((v) => seen.push(v));
  assert.equal(seen.at(-1), false);
  flag.done(true);
  assert.equal(seen.at(-1), true);
  assert.equal(timers.at(-1).ms, 1200);
  timers.at(-1).f();
  assert.equal(seen.at(-1), false);
  flag.done(false); // a copy that failed shows no tick
  assert.equal(seen.at(-1), false);
});

test('a second copy inside the hold starts the hold again', async () => {
  const { createCopyFlag } = await import('../src/lib/copyflag.js');
  const cancelled = [];
  let n = 0;
  const flag = createCopyFlag({ schedule: () => ++n, cancel: (id) => cancelled.push(id) });
  flag.done(true);
  flag.done(true);
  assert.deepEqual(cancelled, [1]);
});

test('the copy button uses the words of the app and the flag', () => {
  const b = strip(read('lib/components/ui/CopyButton.svelte'));
  assert.match(b, /common\.copied/);
  assert.match(b, /createCopyFlag/);
  for (const k of ['common.copy', 'common.copied']) {
    assert.ok(common.en[k] && common.ru[k], k);
  }
  assert.doesNotMatch(common.ru['common.copied'], /(ёшь|ешь|ите)$/);
});

test('the theme change fades on the slow token and leaves video and canvas alone', () => {
  const css = strip(read('small-motion.css'));
  assert.match(css, /:root\.theme-anim[^{]*:not\(video\)[^{]*:not\(canvas\)[^{]*\{[^}]*var\(--dur-slow\)/);
  assert.match(strip(read('lib/stores/theme.js')), /DUR\('--dur-slow'\)/);
});

test('an empty state breathes softly, once, and stands still when motion is reduced, moderate or off', () => {
  const css = strip(read('small-motion.css'));
  assert.match(css, /\.empty-ic\s*\{[^}]*animation:\s*breathe/);
  assert.match(css, /@keyframes breathe\s*\{[^}]*scale/);
  assert.match(css, /\[data-motion="reduced"\][^{]*\.empty-ic[^{]*\{[^}]*animation:\s*none/);
  assert.match(css, /\[data-motion="moderate"\][^{]*\.empty-ic[^{]*\{[^}]*animation:\s*none/);
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)[\s\S]*\.empty-ic[\s\S]*animation:\s*none/);
  // only transform and opacity move
  const kf = css.match(/@keyframes breathe\s*\{([\s\S]*?)\}\s*\}/)?.[1] || css.match(/@keyframes breathe\s*\{([\s\S]*?)\n\}/)?.[1] || '';
  assert.doesNotMatch(kf, /(width|height|top|left|margin)\s*:/);
});

test('nothing of part 1d depends on a literal curve: the spring is the token, so "moderate" has none', () => {
  for (const f of OWN) assert.doesNotMatch(strip(read(f)), /cubic-bezier\(|linear\(/, f);
});
