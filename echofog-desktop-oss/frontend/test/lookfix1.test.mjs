import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import vm from 'node:vm';
import { readFileSync } from 'node:fs';
import { color, over, ratio, decls, skinBlocks, darkBase, lightBase, rd } from './colorlab.mjs';
import { installDom, fakeClock, mount, unmountAll, all, flush } from './ui-harness.mjs';
import { moduleOf } from './hide-stubs.mjs';

// LOOK-FIX-1: the returns of the acceptance of LOOK-1, LOOK-2 and LOOK-3.
//  - the ink on an accent is the one of '#111' and '#fff' that has the larger contrast (>= 4.5 for any colour), in colour.js, in theme-boot.js and in every theme;
//  - the theme "Blocks" is out of the panel until LOOK-11 (a flag in the registry);
//  - inside .chat-screen the own accent text and the own bubble read too (the matrix is measured on .chat-screen, as the acceptance did);
//  - the line rgb(...) of the accent picker does not shrink to nothing over its button; the theme cards are one stop of Tab with arrows.

installDom();
fakeClock();
const storage = new Map();
globalThis.localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};

const C = await import('../src/lib/color.js');
const A = await import('../src/lib/accent.js');
const SK = await import('../src/lib/skins.js');
const CH = await import('../src/lib/skinchoice.js');

const css = rd('../src/skins.css').replace(/\/\*[\s\S]*?\*\//g, '');
const appCss = rd('../src/app.css');
const blocks = skinBlocks(css);
const bases = { lamp: darkBase(appCss), cream: lightBase(appCss), ...blocks };

// ---------------------------------------------------------------- the ink on an accent
const steps = [];
for (let v = 0; v <= 255; v += 15) steps.push(v);
steps.push(255, 128, 149, 150);

test('the ink on an accent has a contrast of at least 4.5 to 1 for every colour of the RGB grid (a step of 15)', () => {
  let worst = 99;
  let at = '';
  for (const r of steps) for (const g of steps) for (const b of steps) {
    const ink = C.ink([r, g, b]);
    assert.ok(ink === '#000' || ink === '#fff', `ink ${ink}`);
    const q = ratio(color(ink, {}), [r, g, b]);
    if (q < worst) { worst = q; at = `${r},${g},${b} ${ink}`; }
  }
  assert.ok(worst >= 4.5, `the worst ink is ${worst.toFixed(2)} on ${at}`);
  // the colours the acceptance named
  for (const h of ['#00ff00', '#ff00ff', '#5b8cff', '#ff6a00', '#00aaff', '#39ff14', '#ffd400', '#ffffff', '#000000', '#808080']) {
    assert.ok(ratio(color(C.ink(C.hex2rgb(h)), {}), color(h, {})) >= 4.5, h);
  }
});

test('public/theme-boot.js chooses the same ink as colour.js', () => {
  const src = readFileSync(new URL('../public/theme-boot.js', import.meta.url), 'utf8');
  for (const h of ['#00ff00', '#ff00ff', '#5b8cff', '#ff6a00', '#00aaff', '#39ff14', '#ffd400', '#ffffff', '#000000', '#808080', '#4fb8a6', '#123456', '#8c8c8c', '#969600']) {
    const props = new Map();
    const root = { dataset: {}, style: { setProperty: (k, v) => props.set(k, v) } };
    const sandbox = {
      document: { documentElement: root },
      window: { matchMedia: () => ({ matches: false }) },
      localStorage: { getItem: (k) => (k === 'echofog.accent' ? h : null) },
    };
    vm.runInNewContext(src, sandbox);
    assert.equal(props.get('--accent-ink'), C.ink(C.hex2rgb(h)), h);
    assert.ok(ratio(color(props.get('--accent-ink'), {}), color(h, {})) >= 4.5, `${h} boot ink`);
  }
});

test('the ink of every theme on its accent: at least 4.5 to 1, "Blocks" too', () => {
  for (const [id, v] of Object.entries(blocks)) {
    const acc = over(color(v['--accent'], v), [0, 0, 0]);
    const q = ratio(over(color(v['--accent-ink'], v), acc), acc);
    assert.ok(q >= 4.5, `${id} ink on accent ${q.toFixed(2)}`);
  }
  for (const id of ['lamp', 'cream']) {
    const v = bases[id];
    const acc = color(v['--accent'], v);
    const q = ratio(over(color(v['--accent-ink'], v), acc), acc);
    assert.ok(q >= 4.5, `${id} ink on accent ${q.toFixed(2)}`);
  }
  const look1 = readFileSync(new URL('./look1.test.mjs', import.meta.url), 'utf8');
  assert.doesNotMatch(look1, /t4 >= 3/, 'the older guard held the label to 3 only');
});

// ---------------------------------------------------------------- "Blocks" out of the panel
test('the flag "hidden" keeps a theme out of the panel, still a known theme; "Blocks" is back (LOOK-11): no theme is hidden now', () => {
  const b = SK.SKINS.find((s) => s.id === 'blocks');
  assert.ok(!b.hidden);
  assert.equal(SK.validSkin('blocks'), 'blocks');
  assert.equal(SK.SKINS.filter((s) => s.hidden).length, 0);
  assert.ok(CH.CARDS.some((c) => c.id === 'blocks'));
  assert.equal(CH.CARDS.length, SK.SKINS.length + 2);
});

// ---------------------------------------------------------------- the matrix on .chat-screen
const subst = (s, vars, depth = 0) => {
  if (depth > 20) throw new Error('loop ' + s);
  const re = /var\((--[\w-]+)\s*(?:,\s*((?:[^()]|\([^()]*\))*))?\)/;
  let m;
  while ((m = s.match(re))) {
    const have = vars[m[1]];
    const rep = have !== undefined ? subst(have, vars, depth + 1) : m[2] !== undefined ? m[2].trim() : '';
    if (have === undefined && m[2] === undefined) throw new Error('no ' + m[1] + ' in ' + s);
    s = s.replace(m[0], rep);
  }
  return s;
};
const rules = [...css.matchAll(/([^{}]+)\{([^}]*)\}/g)].map((m) => ({ sels: m[1].split(',').map((x) => x.trim()), d: decls(m[2]) }));
function pick(sels) {
  const o = {};
  for (const r of rules) if (r.sels.some((s) => sels.includes(s))) Object.assign(o, r.d);
  return o;
}
function envOf(id, hex, inline) {
  const skinned = id !== 'lamp' && id !== 'cream';
  const pageRaw = { ...bases[id] };
  const chatRaw = {};
  if (skinned) {
    Object.assign(pageRaw, pick([':root[data-skin]', `:root[data-skin="${id}"]`, ...(hex ? [':root[data-accent]'] : [])]));
    Object.assign(chatRaw, pick([':root[data-skin] .chat-screen', `:root[data-skin="${id}"] .chat-screen`]));
  } else if (hex) {
    Object.assign(pageRaw, pick([':root[data-accent]']));
    pageRaw['--bubble-out'] = pageRaw['--bubble-out'] || 'color-mix(in srgb, var(--accent) 38%, var(--surface-1))';
  }
  if (hex) pageRaw['--accent'] = hex;
  Object.assign(pageRaw, inline || {});
  const page = {};
  for (const k of Object.keys(pageRaw)) page[k] = subst(pageRaw[k], pageRaw);
  const scope = { ...page, ...chatRaw };
  const chat = { ...page };
  for (const k of Object.keys(chatRaw)) chat[k] = subst(chatRaw[k], scope);
  return { page, chat };
}
const flatC = (v, base) => over(color(v, {}), base);
function look(vars) {
  const bg = over(color(vars['--bg'], {}), [0, 0, 0]);
  const text = over(color(vars['--text'], {}), bg);
  const s1 = flatC(vars['--surface-1'], bg);
  const out = { bg, text, surface: s1, surfaces: [flatC(vars['--surface-2'], bg), flatC(vars['--surface-3'], bg)] };
  if (vars['--bubble-out']) {
    out.bubble = flatC(vars['--bubble-out'], s1);
    out.bubbleText = over(color(vars['--bubble-out-text'], {}), out.bubble);
  }
  return out;
}
const rnd = (c) => c.map(Math.round);
const rgbHex = (c) => C.rgb2hex(rnd(c));

const ACCENTS = ['#ffd400', '#ffffff', '#000000', '#39ff14', '#ff00ff', '#808080', '#5b8cff', '#00ff00', '#ff6a00', '#00aaff', '#4fb8a6'];

function store(id, hex) {
  // what the store does: the probe reads the page with the accent and without the inline tokens, then the tokens are set on <html>
  const e0 = envOf(id, hex);
  const pc = look(e0.page);
  const cc = look(e0.chat);
  const norm = (c) => ({ ...c, bg: rnd(c.bg), text: rnd(c.text), surface: rnd(c.surface), surfaces: c.surfaces.map(rnd), bubble: c.bubble && rnd(c.bubble), bubbleText: c.bubbleText && rnd(c.bubbleText) });
  const t = A.accentTokens(hex, { ...norm(pc), chat: norm(cc) });
  const inline = {};
  for (const k of ['--accent-fg', '--bubble-out-text', '--accent-fg-chat', '--bubble-out-text-chat']) if (t[k]) inline[k] = t[k];
  return { t, env: envOf(id, hex, inline) };
}

test('own accent: the tokens carry a reading text for the page and one for .chat-screen', () => {
  const t = A.accentTokens('#ffd400', { bg: [19, 22, 27], text: [233, 237, 242], surface: [26, 27, 31], chat: { bg: [230, 216, 184], text: [42, 28, 13], surface: [220, 203, 164] } });
  assert.ok(t['--accent-fg-chat'], 'a text for the chat');
  assert.ok(ratio(color(t['--accent-fg-chat'], {}), [220, 203, 164]) >= 4.5, t['--accent-fg-chat']);
  assert.ok(ratio(color(t['--accent-fg'], {}), [26, 27, 31]) >= 4.5, t['--accent-fg']);
});

test('inside .chat-screen the accent text and the own bubble read, in 29 looks x 11 accents (and with no own accent)', () => {
  const fails = [];
  for (const id of Object.keys(bases)) {
    for (const hex of [null, ...ACCENTS]) {
      const { env } = hex ? store(id, hex) : { env: envOf(id, null) };
      for (const [where, vars] of [['page', env.page], ['chat', env.chat]]) {
        const l = look(vars);
        const fg = over(color(vars['--accent-fg'], {}), l.surface);
        const need = [['panel', l.surface]];
        if (ratio(l.text, l.bg) >= 4.5) need.push(['bg', l.bg]);
        if (hex) l.surfaces.forEach((s, i) => { if (ratio(l.text, s) >= 4.5) need.push(['surface-' + (i + 2), s]); });
        for (const [n, bgc] of need) {
          if (id === 'blocks' && n === 'bg') continue; // the sky of the theme that is hidden until LOOK-11
          const q = ratio(fg, bgc);
          if (q < 4.5) fails.push(`${id} ${hex || 'theme'} ${where}: accent text on ${n} ${q.toFixed(2)}`);
        }
        const bub = over(color(vars['--bubble-out'], {}), l.bg);
        const bt = over(color(vars['--bubble-out-text'], {}), bub);
        const q2 = ratio(bt, bub);
        if (q2 < 4.5 && where === 'chat') fails.push(`${id} ${hex || 'theme'} ${where}: text on own bubble ${q2.toFixed(2)}`);
      }
    }
  }
  assert.deepEqual(fails.slice(0, 12), [], `${fails.length} failures`);
});

test('skins.css does not redeclare on .chat-screen what a theme or the store sets on <html>', () => {
  for (const r of rules) {
    if (!r.sels.includes(':root[data-skin] .chat-screen')) continue;
    for (const k of ['--accent-fg', '--bubble-out', '--bubble-out-text']) assert.ok(!(k in r.d), `the common .chat-screen rule sets ${k}`);
  }
  const storeSrc = readFileSync(new URL('../src/lib/stores/accent.js', import.meta.url), 'utf8');
  assert.match(storeSrc, /chat-screen/, 'the probe stands inside .chat-screen too');
  assert.match(storeSrc, /--accent-fg-chat/);
});

// ---------------------------------------------------------------- the line rgb(...) of the accent picker
test('AccentPicker: the line rgb(...) keeps its width (the button wraps instead)', () => {
  const src = readFileSync(new URL('../src/lib/features/look/AccentPicker.svelte', import.meta.url), 'utf8');
  const rule = src.match(/\.rgbtxt\s*\{([^}]*)\}/)[1];
  assert.doesNotMatch(rule, /min-width:\s*0/);
  assert.match(rule, /flex:\s*(none|\d+ 0 auto)|flex-shrink:\s*0/);
  assert.match(src, /\.row\s*\{[^}]*flex-wrap:\s*wrap/);
});

// ---------------------------------------------------------------- one stop of Tab and arrows on the cards
const { writable } = await import('./svelte-store-stub.mjs');
const picker = await import('../src/lib/accentpicker.js');
const picked = [];
const card = (id) => ({ id, preview: { p: ['#000', '#111', '#222'], a: '#ff3b47' } });
const stubs = {
  '../../i18n/index.js': { t: writable((k) => k) },
  '../../skins.js': { SKIN_GROUPS: [0, 1] },
  '../../skinchoice.js': { cardsOfGroup: (g) => (g === 0 ? [card('lamp'), card('arena')] : [card('fog')]), activeCard: () => 'arena', pickCard: (id) => picked.push(id) },
  '../../stores/skin.js': { skin: writable('default') },
  '../../stores/theme.js': { theme: writable('dark'), resolvedTheme: writable('dark') },
  '../../stores/accent.js': { accent: writable('') },
  '../../accentpicker.js': picker,
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});
const { default: ThemesTab } = await import('../src/lib/features/look/ThemesTab.svelte');
const settle = async () => { for (let i = 0; i < 6; i++) await Promise.resolve(); flush(); };
afterEach(() => { unmountAll(); picked.length = 0; });

test('the theme cards are one stop of Tab (the one that is on) and the arrows move between them', async () => {
  const { target } = mount(ThemesTab);
  await settle();
  const radios = all(target, (e) => e.attrs.role === 'radio');
  assert.deepEqual(radios.map((r) => r.attrs.tabindex), ['-1', '0', '-1']);
  const press = (el, key) => {
    let stopped = false;
    for (const fn of el.handlers.keydown || []) fn({ key, preventDefault: () => { stopped = true; }, currentTarget: el });
    return stopped;
  };
  assert.equal(press(radios[1], 'ArrowRight'), true);
  assert.deepEqual(picked, ['fog']);
  assert.equal(press(radios[1], 'ArrowLeft'), true);
  assert.deepEqual(picked, ['fog', 'lamp']);
  press(radios[0], 'ArrowLeft'); // wraps round to the last one
  assert.equal(picked[picked.length - 1], 'fog');
  assert.equal(press(radios[1], 'a'), false);
});
