import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import {
  MAX_TILES, TILE_W, TILE_H, MAX_COLS, HOLD_MS, FRAME_FIELDS, frameFrom, gridFor, visibleTiles, renderFrame, boothMenuItems, boothRefusal,
  noteText, createBoothFlow,
} from '../src/lib/booth.js';
import { fromGroupEvent, EVENT_TYPES, SWITCHES } from '../src/lib/callevents.js';
import booth from '../src/lib/i18n/ns/booth.js';

// MSG-BOOTH-1 (docs/protocol/v2/photobooth.md): the photo booth of a call. What each test guards: the room hears about the
// snapshot before the picture exists, a room that has the booth off takes the button away and the core refuses without it,
// the frame holds only whitelisted fields, the picture holds only the tiles on the screen, the event reaches the screen's bus.

const read = (p) => (existsSync(new URL('../src/' + p, import.meta.url)) ? readFileSync(new URL('../src/' + p, import.meta.url), 'utf8') : '');
const t = (key, p = {}) => `${key}${p.n !== undefined ? ':' + p.n : ''}${p.name !== undefined ? ':' + p.name : ''}`;

test('the limits: at most 36 tiles of 320x180 in at most 6 columns, one snapshot in 10 seconds', () => {
  assert.equal(MAX_TILES, 36);
  assert.equal(TILE_W, 320);
  assert.equal(TILE_H, 180);
  assert.equal(MAX_COLS, 6);
  assert.equal(HOLD_MS, 10000);
});

test('the frame is built from the whitelist only: title, subtitle, accent, date', () => {
  assert.deepEqual(FRAME_FIELDS, ['title', 'subtitle', 'accent', 'date']);
  const f = frameFrom({
    title: 'Ночной клуб', subtitle: 'Комната 1', accent: '#12ab9f', date: '2026-11-17',
    peerId: 'abcd', members: ['a', 'b'], link: 'echofog://x', ip: '10.0.0.1', __proto__: { evil: 1 },
  });
  assert.deepEqual(Object.keys(f).sort(), ['accent', 'date', 'subtitle', 'title']);
  assert.equal(f.title, 'Ночной клуб');
  assert.equal(f.accent, '#12ab9f');
});

test('a frame field that is too long, has control characters or is not a colour is cleaned', () => {
  const f = frameFrom({ title: 'a'.repeat(100), subtitle: 'x\u0000y\nz', accent: 'red; background:url(x)', date: 5 });
  assert.equal(f.title.length, 40);
  assert.ok(!/[\u0000-\u001f]/.test(f.subtitle));
  assert.match(f.accent, /^#[0-9a-f]{6}$/i, 'a colour that is not #rrggbb is replaced by the default');
  assert.equal(typeof f.date, 'string');
  assert.deepEqual(frameFrom(null), frameFrom({}));
  assert.deepEqual(frameFrom('text'), frameFrom({}));
});

test('the grid: columns grow with the tiles, never above 6, the size follows', () => {
  assert.deepEqual(gridFor(1).cols, 1);
  assert.equal(gridFor(4).cols, 2);
  assert.equal(gridFor(36).cols, 6);
  assert.equal(gridFor(36).rows, 6);
  assert.equal(gridFor(100).cols, 6, 'more than 36 is cut to 36');
  assert.equal(gridFor(100).rows, 6);
  assert.equal(gridFor(0).cols, 1, 'at least one');
  const g = gridFor(5);
  assert.equal(g.rows, Math.ceil(5 / g.cols));
  assert.ok(g.width >= g.cols * TILE_W && g.height >= g.rows * TILE_H, 'room for the tiles and the frame');
});

function fakeTile(name, { w = 320, h = 180, hidden = false, video = true } = {}) {
  const v = video ? { tagName: 'VIDEO', videoWidth: 640, videoHeight: 360, readyState: 4 } : null;
  return {
    name,
    dataset: { stream: name }, // the tile's stream ID: its picture comes from the snapshot service
    getBoundingClientRect: () => ({ width: hidden ? 0 : w, height: hidden ? 0 : h, top: 0, left: 0, bottom: h, right: w }),
    querySelector: (sel) => (sel === 'video' ? v : null),
    isHidden: hidden,
  };
}
const rootOf = (tiles) => ({ querySelectorAll: (sel) => (sel === '.tile, .vframe' ? tiles : []) });

test('the picture holds only the tiles that are on the screen: hidden tiles are left out, and at most 36 are taken', () => {
  const tiles = [fakeTile('a'), fakeTile('b', { hidden: true }), fakeTile('c'), fakeTile('d', { w: 0, h: 0 })];
  assert.deepEqual(visibleTiles(rootOf(tiles)).map((x) => x.el.name), ['a', 'c']);
  const many = Array.from({ length: 50 }, (_, i) => fakeTile('t' + i));
  assert.equal(visibleTiles(rootOf(many)).length, 36);
  assert.deepEqual(visibleTiles(null), []);
});

test('a tile with nested frames is taken once', () => {
  const outer = fakeTile('outer');
  const inner = fakeTile('inner');
  outer.contains = (x) => x === inner;
  inner.contains = () => false;
  assert.deepEqual(visibleTiles(rootOf([outer, inner])).map((x) => x.el.name), ['outer']);
});

function fakeCanvas() {
  const calls = { text: [], images: 0, rects: 0, size: null };
  const ctx = {
    fillStyle: '', font: '', textBaseline: '', textAlign: '',
    fillRect() { calls.rects++; }, drawImage() { calls.images++; }, fillText(s) { calls.text.push(s); },
    strokeRect() {}, save() {}, restore() {}, measureText: (s) => ({ width: s.length * 7 }),
  };
  const canvas = {
    set width(v) { calls.size = { ...(calls.size || {}), w: v }; }, set height(v) { calls.size = { ...(calls.size || {}), h: v }; },
    get width() { return calls.size?.w; }, get height() { return calls.size?.h; },
    getContext: () => ctx,
    toDataURL: (type) => { calls.type = type; return 'data:image/png;base64,QUJD'; },
  };
  return { canvas, calls };
}

test('the frame draws only its whitelisted texts, and every tile with a picture is drawn once', async () => {
  const { canvas, calls } = fakeCanvas();
  const tiles = visibleTiles(rootOf([fakeTile('a'), fakeTile('b'), fakeTile('c', { video: false })]));
  // the pictures come from the snapshot service (STREAM-FREEZE-3): a and b have one, c has none
  const snaps = { get: async (key) => (key === 'a' || key === 'b' ? { width: 640, height: 360 } : null) };
  const b64 = await renderFrame(tiles, frameFrom({ title: 'Клуб', subtitle: 'Комната', date: '2026-11-17', peerName: 'Боб' }), { canvas, snaps });
  assert.equal(b64, 'QUJD', 'the PNG is returned as base64 without the prefix');
  assert.equal(calls.type, 'image/png');
  assert.equal(calls.images, 2, 'a tile without a picture draws no picture');
  for (const s of calls.text) assert.ok(['Клуб', 'Комната', '2026-11-17'].includes(s), `text outside the frame whitelist: ${s}`);
  assert.ok(calls.size.w > 0 && calls.size.h > 0 && calls.size.w <= 6 * TILE_W + 200);
});

test('a snapshot asks the room first and the picture is made only after the answer', async () => {
  const log = [];
  const flow = createBoothFlow({
    app: {
      BoothSnap: async (...a) => { log.push(['snap', ...a]); },
      BoothSavePNG: async (b) => { log.push(['save', b]); return '/tmp/booth-1.png'; },
    },
    render: async () => { log.push(['render']); return 'QUJD'; },
    tilesOf: () => [{ el: {} }, { el: {} }, { el: {} }],
    now: () => 100000,
  });
  const r = await flow.take({ group: 'g1', room: 'r1', callId: 'c1', root: {}, frame: {} });
  assert.deepEqual(log.map((x) => x[0]), ['snap', 'render', 'save'], 'the room is told before the picture exists');
  assert.deepEqual(log[0], ['snap', 'g1', 'r1', 'c1', 3]);
  assert.equal(r.path, '/tmp/booth-1.png');
  assert.equal(r.dataUrl, 'data:image/png;base64,QUJD');
  assert.equal(r.tiles, 3);
});

test('a refusal of the room means no picture: nothing is rendered or saved', async () => {
  const log = [];
  const flow = createBoothFlow({
    app: { BoothSnap: async () => { throw new Error('app: the photo booth is off in this room'); }, BoothSavePNG: async () => { log.push('save'); } },
    render: async () => { log.push('render'); return ''; },
    tilesOf: () => [{ el: {} }],
    now: () => 0,
  });
  const r = await flow.take({ group: 'g', room: 'r', callId: 'c', root: {}, frame: {} });
  assert.ok(r.error.includes('off'), 'the core\'s reason comes back');
  assert.deepEqual(log, [], 'no picture is made, none is saved');
});

test('an empty screen is not a snapshot: the room is not told', async () => {
  let asked = 0;
  const flow = createBoothFlow({ app: { BoothSnap: async () => { asked++; }, BoothSavePNG: async () => '' }, render: async () => '', tilesOf: () => [], now: () => 0 });
  const r = await flow.take({ group: 'g', room: 'r', callId: 'c', root: {}, frame: {} });
  assert.ok(r.error);
  assert.equal(asked, 0);
});

test('the button holds for ten seconds after a snapshot, whatever the core says', async () => {
  let n = 0;
  let at = 0;
  const flow = createBoothFlow({
    app: { BoothSnap: async () => { n++; }, BoothSavePNG: async () => 'p' }, render: async () => 'QUJD', tilesOf: () => [{ el: {} }], now: () => at,
  });
  const args = { group: 'g', room: 'r', callId: 'c', root: {}, frame: {} };
  assert.ok(!(await flow.take(args)).error);
  at = 9000;
  assert.ok((await flow.take(args)).error, 'inside the ten seconds');
  assert.equal(n, 1);
  at = 10001;
  assert.ok(!(await flow.take(args)).error);
  assert.equal(n, 2);
});

test('sending goes through the node as an ordinary file, export and discard go to the node', async () => {
  const log = [];
  const flow = createBoothFlow({
    app: {
      SendBoothToChat: async (...a) => log.push(['send', ...a]), ExportBooth: async (p) => { log.push(['export', p]); return '/dl/x.png'; },
      DiscardBooth: async (p) => log.push(['discard', p]),
    },
    render: async () => '', tilesOf: () => [], now: () => 0,
  });
  await flow.send({ kind: 'group', id: 'g1' }, '/tmp/b.png');
  assert.equal(await flow.export('/tmp/b.png'), '/dl/x.png');
  await flow.discard('/tmp/b.png');
  assert.deepEqual(log, [['send', 'group', 'g1', '/tmp/b.png'], ['export', '/tmp/b.png'], ['discard', '/tmp/b.png']]);
});

test('the menu: the booth is offered in a room call while the room allows it; the switch is always there', () => {
  const on = boothMenuItems({ isRoom: true, inCall: true, switches: {}, t });
  assert.deepEqual(on.map((i) => i.id), ['booth:take', 'sw:snap']);
  assert.equal(on[1].label, 'booth.roomOff');
  const off = boothMenuItems({ isRoom: true, inCall: true, switches: { snap: false }, t });
  assert.deepEqual(off.map((i) => i.id), ['sw:snap'], 'with the switch off the button is not shown');
  assert.equal(off[0].label, 'booth.roomOn');
  assert.deepEqual(boothMenuItems({ isRoom: false, inCall: true, switches: {}, t }), [], 'not a room: no booth');
  assert.deepEqual(boothMenuItems({ isRoom: true, inCall: false, switches: {}, t }), [], 'not in the call: no booth');
});

test('the core\'s words are turned into the screen\'s: off, too fast, not a group call, other', () => {
  assert.equal(boothRefusal('app: the photo booth is off in this room', t), 'booth.err.off');
  assert.equal(boothRefusal('app: too many events', t), 'booth.err.fast');
  assert.equal(boothRefusal('booth: only in the call of a group', t), 'booth.err.group');
  assert.equal(boothRefusal('whatever', t), 'booth.err.other');
  assert.equal(boothRefusal('', t), 'booth.err.other');
});

test('the note to the others tells that somebody took a snapshot, with how many tiles, and never a picture', () => {
  const s = noteText({ from: 'bob', tiles: 6 }, 'Боб', t);
  assert.ok(s.includes('booth.note'));
  assert.ok(s.includes('6') && s.includes('Боб'));
});

test('the node\'s event reaches the screen\'s bus as a snap with the tile count, and a bad one does not', () => {
  assert.deepEqual(EVENT_TYPES.snap, { screen: 'callsnap', switch: 'snap' });
  assert.ok(SWITCHES.includes('snap'));
  const ok = fromGroupEvent({ kind: 'callsnap', groupId: 'g', room: 'r', callId: 'c', from: 'bob', snapTiles: 6 });
  assert.deepEqual(ok, { type: 'snap', group: 'g', room: 'r', callId: 'c', from: 'bob', tiles: 6 });
  for (const bad of [0, 37, -1, 'x', undefined, 1.5]) {
    assert.equal(fromGroupEvent({ kind: 'callsnap', groupId: 'g', room: 'r', callId: 'c', from: 'bob', snapTiles: bad }), null, String(bad));
  }
  const sw = fromGroupEvent({ kind: 'callcfg', groupId: 'g', room: 'r', callId: 'c', switches: { snap: false, other: false } });
  assert.deepEqual(sw.switches, { snap: false }, 'the switch of the booth is read from a room setting');
});

test('the texts: the same keys in ru and en, with the honest note about screen recording, no first person about the user', () => {
  const en = Object.keys(booth.en).sort();
  const ru = Object.keys(booth.ru).sort();
  assert.deepEqual(en, ru);
  for (const k of ['booth.take', 'booth.roomOn', 'booth.roomOff', 'booth.honest', 'booth.note', 'booth.send', 'booth.save', 'booth.discard',
    'booth.err.off', 'booth.err.fast', 'booth.err.group', 'booth.err.other', 'booth.preview', 'booth.tiles']) assert.ok(en.includes(k), k);
  assert.match(booth.en['booth.honest'], /screen record/i);
  assert.match(booth.ru['booth.honest'], /запис[ьи]\s+экрана/i);
  for (const v of Object.values(booth.ru)) assert.ok(!/\b(сделал|сделала|сфотографировал|сфотографировала)\b/i.test(v), 'neutral form: ' + v);
});

test('the call stage is wired: the booth menu items, the dialog and the bus subscription are in the real files', () => {
  const stage = read('lib/components/call/CallStage.svelte');
  assert.match(stage, /import BoothDialog from '\.\/BoothDialog\.svelte'/);
  assert.match(stage, /boothMenuItems\(/);
  assert.match(stage, /<BoothDialog\s[^>]*on:close=\{\(\) => \(boothOpen = false\)\}/);
  assert.match(stage, /\{#if boothOpen\}/);
  assert.match(stage, /id === 'booth:take'\)\s*\{\s*boothOpen = true;/);
  assert.match(stage, /sw:snap|setRoomSwitch/);
  assert.match(read('lib/stores/booth.js'), /callBus\.on\('snap'/);
  assert.match(read('lib/dev/mock.js'), /BoothSnap/);
});
