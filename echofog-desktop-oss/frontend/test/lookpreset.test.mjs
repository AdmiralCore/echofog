import { test } from 'node:test';
import assert from 'node:assert/strict';
import * as P from '../src/lib/look/presets.js';
import { LOOK_DEFAULT } from '../src/lib/stores/look.js';
import { ZONES_DEFAULT } from '../src/lib/stores/zones.js';

// PRESET-1: a preset is a snapshot of the settings of the panel "Appearance". Everything that comes from outside (a code, a file) goes
// through validatePreset: a white list of fields, colours only #rrggbb, numbers within the sliders, themes and scenes from the known
// lists, no CSS, no URL, no HTML. A picture or a video comes only as an attached file.
const zone = (o = {}) => ({ type: 'theme', color: '#1a1a2e', name: '', scene: '', dim: 25, blur: 0, ...o });
const state = (o = {}) => ({
  skin: 'cosmos', theme: 'dark', accent: '#ff8800', fx: true,
  msg: { ...LOOK_DEFAULT, shape: 'round', outCol: '#ffd400', op: 70 },
  zones: { ...ZONES_DEFAULT, zones: { all: zone({ type: 'scene', scene: 'warp' }), rail: zone({ type: 'color', color: '#102030' }), list: zone(), chat: zone() }, float: true, winR: 18 },
  ...o,
});
const preset = (o) => P.makePreset('Mine', state(o));

test('makePreset / validatePreset: the shape {v:1,name,look:{…}} and a full round through the validator', () => {
  const p = preset();
  assert.equal(p.v, 1);
  assert.equal(p.name, 'Mine');
  assert.deepEqual(Object.keys(p.look).sort(), ['accent', 'fx', 'msg', 'skin', 'theme', 'zones']);
  assert.deepEqual(P.validatePreset(JSON.parse(JSON.stringify(p)), { media: true }), p);
  assert.equal(p.look.skin, 'cosmos');
  assert.equal(p.look.zones.zones.all.scene, 'warp');
  assert.equal(p.look.msg.outCol, '#ffd400');
});

test('validatePreset: garbage in, null or defaults out', () => {
  for (const bad of [null, undefined, 5, 'x', [], {}, { v: 2, name: 'a', look: {} }, { v: 1 }, { v: '1', look: {} }]) assert.equal(P.validatePreset(bad), null, JSON.stringify(bad));
  const p = P.validatePreset({ v: 1, name: 'ok', look: 7 });
  assert.ok(p, 'a preset with an empty look is the default look');
  assert.equal(p.look.skin, 'default');
  assert.deepEqual(p.look.msg, LOOK_DEFAULT);
  assert.deepEqual(p.look.zones, ZONES_DEFAULT);
});

test('validatePreset: extra fields are dropped, foreign colours, numbers, themes and scenes become the default of that field', () => {
  const p = P.validatePreset({
    v: 1, name: 'x', evil: '<script>', css: 'body{display:none}', url: 'http://x',
    look: {
      skin: 'nope', theme: 'purple', accent: 'url(javascript:1)', fx: 'yes', extra: 1,
      msg: { ...LOOK_DEFAULT, inCol: 'red', outCol: 'expression(1)', op: 99999, radius: -4, size: 5000, font: '__proto__', gap: 1e9, css: 'x' },
      zones: { zones: { all: { type: 'scene', scene: '../../etc', color: 'rgb(0,0,0)', dim: 1e9, blur: -1, url: 'http://x' }, chat: { type: 'video', name: 'a'.repeat(500) } }, paneOp: 1e6, winR: 'wide', float: 'yes' },
    },
  });
  assert.equal(p.look.skin, 'default');
  assert.equal(p.look.theme, 'system');
  assert.equal(p.look.accent, '');
  assert.equal(p.look.fx, true);
  assert.equal(p.look.msg.inCol, '');
  assert.equal(p.look.msg.outCol, '');
  assert.equal(p.look.msg.op, LOOK_DEFAULT.op);
  assert.equal(p.look.msg.radius, LOOK_DEFAULT.radius);
  assert.equal(p.look.msg.size, LOOK_DEFAULT.size);
  assert.equal(p.look.msg.font, 'theme');
  assert.equal(p.look.msg.gap, LOOK_DEFAULT.gap);
  assert.equal(p.look.zones.zones.all.type, 'theme', 'an unknown scene is no scene');
  assert.equal(p.look.zones.zones.all.dim, 25);
  assert.equal(p.look.zones.zones.chat.type, 'theme', 'a video comes only as a file');
  assert.equal(p.look.zones.paneOp, ZONES_DEFAULT.paneOp);
  assert.equal(p.look.zones.float, false);
  const json = JSON.stringify(p);
  for (const bad of ['evil', 'script', 'display:none', 'http', 'url(', 'expression', 'css']) assert.ok(!json.includes(bad), 'left in: ' + bad);
  assert.deepEqual(Object.keys(p).sort(), ['look', 'name', 'v']);
});

test('validatePreset: the name is plain text of at most 40 characters (no markup, no CSS, no control characters)', () => {
  const n = (s) => P.validatePreset({ v: 1, name: s, look: {} }).name;
  assert.equal(n('<img src=x onerror=alert(1)>Night'), 'img src=x onerror=alert(1)Night'.slice(0, 40));
  assert.ok(!/[<>{}]/.test(n('a{color:red}<b>x</b>')));
  assert.equal(n('x'.repeat(100)).length, 40);
  assert.equal(n('  spaced   out  '), 'spaced out');
  assert.equal(n('tab\tnew\nline\u0000'), 'tab new line');
  assert.equal(n(''), 'Preset');
  assert.equal(n(42), 'Preset');
  assert.equal(n({ toString: () => 'x' }), 'Preset');
});

test('media: an image or a video zone is kept only when the caller says the file is attached', () => {
  const s = state({ zones: { ...ZONES_DEFAULT, zones: { ...ZONES_DEFAULT.zones, chat: zone({ type: 'image', name: 'forest.jpg' }), list: zone({ type: 'video', name: 'rain.mp4' }) } } });
  const p = P.makePreset('m', s);
  assert.equal(p.look.zones.zones.chat.type, 'image');
  assert.equal(P.validatePreset(p).look.zones.zones.chat.type, 'theme');
  assert.equal(P.validatePreset(p).look.zones.zones.chat.name, '');
  assert.equal(P.validatePreset(p, { media: true }).look.zones.zones.chat.type, 'image');
  assert.deepEqual(P.mediaZones(p), ['list', 'chat'].sort((a, b) => ['all', 'rail', 'list', 'chat'].indexOf(a) - ['all', 'rail', 'list', 'chat'].indexOf(b)));
  assert.deepEqual(P.mediaZones(P.stripMedia(p)), []);
});

test('the code efp1:… round: save → code → import gives the same state (without media)', async () => {
  const p = preset();
  const code = await P.encodeCode(p);
  assert.match(code, /^efp1:[A-Za-z0-9_-]+$/);
  assert.ok(code.length < 2000, 'short enough to paste: ' + code.length);
  assert.deepEqual(await P.decodeCode(code), p);
  assert.deepEqual(await P.decodeCode('  ' + code + '\n'), p, 'spaces around a pasted code do no harm');
  const withMedia = P.makePreset('m', state({ zones: { ...ZONES_DEFAULT, zones: { ...ZONES_DEFAULT.zones, chat: zone({ type: 'image', name: 'a.png' }) } } }));
  assert.equal((await P.decodeCode(await P.encodeCode(withMedia))).look.zones.zones.chat.type, 'theme', 'the code carries no media');
});

test('decodeCode refuses what is not a code: wrong prefix, bad base64, bad deflate, not JSON, too long, a bomb', async () => {
  const code = await P.encodeCode(preset());
  const bad = ['', 'abc', 'efp2:' + code.slice(5), 'efp1:', 'efp1:!!!!', 'efp1:' + code.slice(5, 20), 'efp1:' + b64('not deflate at all'), 'efp1:' + 'A'.repeat(20000)];
  for (const s of bad) await assert.rejects(() => P.decodeCode(s), /./, s.slice(0, 20));
  const zeros = await deflate(new Uint8Array(20 * 1024 * 1024));
  assert.ok(zeros.length < 100000, 'the bomb is small on the wire: ' + zeros.length);
  await assert.rejects(() => P.decodeCode('efp1:' + Buffer.from(zeros).toString('base64url')), /big|long|limit/i);
  const notJson = await deflate(new TextEncoder().encode('{"v":1,'));
  await assert.rejects(() => P.decodeCode('efp1:' + Buffer.from(notJson).toString('base64url')));
  const wrong = await deflate(new TextEncoder().encode('{"v":9,"name":"x","look":{}}'));
  await assert.rejects(() => P.decodeCode('efp1:' + Buffer.from(wrong).toString('base64url')));
});
function b64(s) { return Buffer.from(s).toString('base64url'); }
async function deflate(bytes) {
  const cs = new CompressionStream('deflate-raw');
  const w = cs.writable.getWriter();
  w.write(bytes); w.close();
  return new Uint8Array(await new Response(cs.readable).arrayBuffer());
}

const PNG = Uint8Array.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3, 4]);
const MP4 = Uint8Array.from([0, 0, 0, 0x18, 0x66, 0x74, 0x79, 0x70, 0x69, 0x73, 0x6f, 0x6d, 0, 0, 0, 0]);
const EXE = Uint8Array.from([0x4d, 0x5a, 0x90, 0, 3, 0, 0, 0]);

test('the file .efpreset: the preset and its media in one text, and back', () => {
  const p = P.makePreset('m', state({ zones: { ...ZONES_DEFAULT, zones: { ...ZONES_DEFAULT.zones, chat: zone({ type: 'image', name: 'a.png' }), list: zone({ type: 'video', name: 'b.mp4' }) } } }));
  const text = P.packFile(p, { chat: PNG, list: MP4 });
  assert.equal(typeof text, 'string');
  const back = P.unpackFile(text);
  assert.deepEqual(back.preset, p);
  assert.deepEqual([...back.media.chat], [...PNG]);
  assert.deepEqual([...back.media.list], [...MP4]);
  assert.equal(P.sniff(PNG), 'image');
  assert.equal(P.sniff(MP4), 'video');
  assert.equal(P.sniff(EXE), '');
});

test('unpackFile refuses: not JSON, an exe as a picture, a type that does not fit the zone, a file over 25 MB, a media zone with no file, an unknown zone', () => {
  const p = P.makePreset('m', state({ zones: { ...ZONES_DEFAULT, zones: { ...ZONES_DEFAULT.zones, chat: zone({ type: 'image', name: 'a.png' }) } } }));
  assert.throws(() => P.unpackFile('{nope'));
  assert.throws(() => P.unpackFile(P.packFile(p, { chat: EXE })), /signature|type/i);
  assert.throws(() => P.unpackFile(P.packFile(p, { chat: MP4 })), /signature|type/i, 'a video where the zone says picture');
  assert.throws(() => P.unpackFile(P.packFile(p, {})), /missing|media/i);
  const raw = JSON.parse(P.packFile(p, { chat: PNG }));
  raw.media.attic = raw.media.chat;
  assert.throws(() => P.unpackFile(JSON.stringify(raw)), /zone/i);
  const big = new Uint8Array(26 * 1024 * 1024);
  big.set(PNG);
  assert.throws(() => P.packFile(p, { chat: big }), /big|limit|25/i);
  const huge = JSON.stringify({ v: 1, name: 'x', look: {}, media: {}, pad: 'x'.repeat(40 * 1024 * 1024) });
  assert.throws(() => P.unpackFile(huge), /big|limit|25/i);
  const noMedia = P.unpackFile(JSON.stringify({ v: 1, name: 'x', look: {} }));
  assert.deepEqual(noMedia.media, {});
});

test('the own list: at most 20, names kept, rename and delete, ids do not repeat', () => {
  let list = [];
  for (let i = 0; i < 20; i++) list = P.addOwn(list, P.makePreset('p' + i, state()));
  assert.equal(list.length, 20);
  assert.throws(() => P.addOwn(list, P.makePreset('one more', state())), /20|limit/i);
  assert.equal(new Set(list.map((e) => e.id)).size, 20);
  const id = list[3].id;
  list = P.renameOwn(list, id, '<b>New</b>');
  assert.equal(list[3].preset.name, 'bNew/b');
  assert.ok(!/[<>]/.test(list[3].preset.name));
  list = P.removeOwn(list, id);
  assert.equal(list.length, 19);
  assert.ok(!list.some((e) => e.id === id));
  assert.equal(P.removeOwn(list, 'nope').length, 19);
  assert.deepEqual(P.readOwn(JSON.stringify([{ id: 'a', preset: preset() }, { id: 5 }, null, { id: 'b', preset: { v: 1 } }])).map((e) => e.id), ['a']);
  assert.deepEqual(P.readOwn('garbage'), []);
  assert.equal(P.readOwn(JSON.stringify(Array.from({ length: 50 }, (_, i) => ({ id: 'i' + i, preset: preset() })))).length, 20);
});

test('"as it was": one step back, taken before an apply, gone after it is used', () => {
  const h = P.createHistory();
  assert.equal(h.canUndo(), false);
  assert.equal(h.undo(), null);
  h.push({ a: 1 });
  h.push({ a: 2 });
  assert.equal(h.canUndo(), true);
  assert.deepEqual(h.undo(), { a: 2 }, 'the state before the last apply');
  assert.equal(h.canUndo(), false, 'only one step');
  assert.equal(h.undo(), null);
});

test('built-in presets: 4 to 6, all valid, each on a known theme, no media', () => {
  const b = P.BUILTIN;
  assert.ok(b.length >= 4 && b.length <= 6, 'count ' + b.length);
  const ids = new Set();
  for (const e of b) {
    assert.match(e.id, /^[a-z0-9-]+$/);
    ids.add(e.id);
    assert.deepEqual(P.validatePreset(e.preset), e.preset, e.id);
    assert.notEqual(e.preset.look.skin, 'default', e.id);
    assert.deepEqual(P.mediaZones(e.preset), [], e.id);
  }
  assert.equal(ids.size, b.length);
});

test('applyState: the stores are set from a preset in one place, and a preset with the default look puts the defaults back', () => {
  const p = preset();
  const s = P.stateOf(p);
  assert.deepEqual(s, { skin: 'cosmos', theme: 'dark', accent: '#ff8800', fx: true, msg: p.look.msg, zones: p.look.zones });
  assert.deepEqual(P.stateOf(P.validatePreset({ v: 1, name: 'd', look: {} })), { skin: 'default', theme: 'system', accent: '', fx: true, msg: LOOK_DEFAULT, zones: ZONES_DEFAULT });
});

// the two guards of decodeCode, each by itself (the tail of the acceptance of PRESET-1): the length of the code, and what it unpacks to
test('decodeCode, guard 1 alone: a code over 20000 characters is refused as too long, before anything is unpacked', async () => {
  const body = 'A'.repeat(20001);
  await assert.rejects(() => P.decodeCode('efp1:' + body), /too long/);
  // a code of exactly the limit is not refused for its length (it is refused later, as not a preset)
  await assert.rejects(() => P.decodeCode('efp1:' + 'A'.repeat(20000)), (e) => !/too long/.test(e.message));
});

test('decodeCode, guard 2 alone: a short code that unpacks to more than 64 KB is refused as too much', async () => {
  const zeros = await deflate(new Uint8Array(70000));
  const code = 'efp1:' + Buffer.from(zeros).toString('base64url');
  assert.ok(code.length < 2000, 'the code itself is short: ' + code.length);
  await assert.rejects(() => P.decodeCode(code), /too much/);
  // 64 KB of JSON is the edge: a preset that padded to under the limit still has to be a preset, so it is refused for that, not for size
  const edge = await deflate(new TextEncoder().encode(JSON.stringify({ v: 1, name: 'x', look: {}, pad: 'x'.repeat(60000) })));
  const p = await P.decodeCode('efp1:' + Buffer.from(edge).toString('base64url'));
  assert.deepEqual(Object.keys(p).sort(), ['look', 'name', 'v'], 'under the limit it is read, the padding is dropped');
});
