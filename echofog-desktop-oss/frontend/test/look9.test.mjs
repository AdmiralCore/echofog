import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const css = readFileSync(new URL('../src/skins.css', import.meta.url), 'utf8');
const MARK = '/* LOOK-9: effects of the plain and atmospheric themes */';
const at = css.indexOf(MARK);
const end = css.indexOf('/* LOOK-11:');
const section = at < 0 ? '' : css.slice(at, end < 0 ? undefined : end);
const IDS = ['fog', 'midnight', 'inferno', 'heaven', 'medieval', 'cosmos', 'neon', 'sakura', 'term', 'gold'];

function rulesOf(text) {
  const flat = text.replace(/\/\*[\s\S]*?\*\//g, '');
  const out = [];
  const re = /([^{}]+)\{((?:[^{}]|\{[^{}]*\})*)\}/g;
  let m;
  while ((m = re.exec(flat))) out.push({ sel: m[1].trim(), body: m[2] });
  return out;
}
const rules = rulesOf(section);
const plain = rules.filter((r) => !r.sel.startsWith('@'));

test('the block of LOOK-9 exists in skins.css', () => {
  assert.ok(at > 0, 'marker');
  assert.ok(plain.length > 60);
});

test('every theme of the two groups has a layer effect in the zones', () => {
  for (const id of IDS) {
    assert.ok(plain.some((r) => r.sel.includes(`[data-skin="${id}"]`) && /\.look-layers\[data-zone="(rail|list|chat)"\]/.test(r.sel)), id);
  }
});

test('nothing of the default look is touched: every selector starts with a theme', () => {
  for (const r of plain) {
    for (const s of r.sel.split(',')) {
      assert.match(s.trim(), /^:root\[data-skin(="(fog|midnight|inferno|heaven|medieval|cosmos|neon|sakura|term|gold)")?\](\[data-fx="on"\])?/, s.trim().slice(0, 90));
    }
  }
});

test('no selector of the sample is left (.fx, .bub, #app, data-theme, call widget)', () => {
  const body = section.replace(/\/\*[\s\S]*?\*\//g, '');
  assert.doesNotMatch(body, /(^|[\s,>])\.fx\b/);
  assert.doesNotMatch(body, /\.bub\b|#app\b|\[data-theme=|\.callw|\.av\.speaking/);
});

test('animations: only under data-fx="on", every name has keyframes, nothing flashes faster than 3 times a second', () => {
  const kf = new Set([...(css + readFileSync(new URL('../src/effects.css', import.meta.url), 'utf8')).matchAll(/@keyframes\s+([\w-]+)/g)].map((m) => m[1]));
  for (const r of plain) {
    for (const d of r.body.split(';')) {
      const m = /^\s*animation\s*:\s*([\w-]+)\s+([\d.]+)(m?s)/i.exec(d);
      if (!m) continue;
      assert.match(r.sel, /\[data-fx="on"\]/, r.sel.slice(0, 80));
      assert.ok(kf.has(m[1]), `keyframes ${m[1]}`);
      const sec = m[3] === 'ms' ? Number(m[2]) / 1000 : Number(m[2]);
      assert.ok(sec >= 0.34, `${m[1]} ${sec}s`);
    }
  }
});

test('no blur on the effects or on the messages (backdrop-filter)', () => {
  assert.doesNotMatch(section.replace(/\/\*[\s\S]*?\*\//g, ''), /backdrop-filter/);
});

test('the layer sits behind the content of its zone: the zones are isolated, the layer is at -1, for a chosen theme only', () => {
  const iso = plain.find((r) => /isolation\s*:\s*isolate/.test(r.body));
  assert.ok(iso, 'isolation rule');
  for (const z of ['.shell > nav', '.chats aside', '.chat-screen']) assert.ok(iso.sel.includes(z), z);
  assert.match(iso.sel, /:root\[data-skin\]/);
  const lay = rules.find((r) => /^:root\[data-skin\]\s+\.look-layers$/.test(r.sel));
  assert.ok(lay && /z-index\s*:\s*-1/.test(lay.body));
});

test('own bubbles with a dark gradient set a readable text colour', () => {
  for (const r of plain) {
    if (/\.mrow\.mine \.msg/.test(r.sel) && /gradient/.test(r.body)) assert.match(r.body, /(^|;)\s*color\s*:/, r.sel);
  }
});
