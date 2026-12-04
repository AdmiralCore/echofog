import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { installDom, fakeClock, mount, unmountAll, all, byClass, byTag, flush } from './ui-harness.mjs';
import { moduleOf } from './hide-stubs.mjs';
import * as rules from '../src/lib/album.js';
import * as thumbRules from '../src/lib/thumb.js';

const { DM_THUMB, DM_THUMBS, GROUP_THUMB, dmThumbs, fileThumb, thumbOf } = thumbRules;

// E29-ALBUM-THUMBS-1: what a receiver draws out of the metadata of somebody else, and the grid that draws it.

installDom();
fakeClock();
Object.assign(document, { hasFocus: () => true, addEventListener() {}, removeEventListener() {}, visibilityState: 'visible' });
globalThis.setInterval = () => 0;
globalThis.localStorage = { getItem: () => null, setItem() {} };
const { writable } = await import('./svelte-store-stub.mjs');

// ---- pictures that are only their headers: nothing here decodes them --------------------------------------------
const u16 = (n) => [n >> 8, n & 255];
const sof = (w, h, marker = 0xc0) => [0xff, marker, 0, 11, 8, ...u16(h), ...u16(w), 1, 1, 0x11, 0];
const jpg = (w, h, { before = [], pad = 0 } = {}) => Buffer.from([0xff, 0xd8, 0xff, 0xe0, 0, 4, 1, 2, ...before, ...sof(w, h),
  0xff, 0xda, 0, 8, 1, 1, 0, 0, 0x3f, 0, ...new Array(pad).fill(1), 0xff, 0xd9]);
const le = (n, k) => Array.from({ length: k }, (_, i) => (n >> (8 * i)) & 255);
const chunk = (id, data) => [...Buffer.from(id), ...le(data.length, 4), ...data, ...(data.length & 1 ? [0] : [])];
const riff = (...chunks) => { const body = [...Buffer.from('WEBP'), ...chunks.flat()]; return Buffer.from([...Buffer.from('RIFF'), ...le(body.length, 4), ...body]); };
const vp8l = (w, h) => chunk('VP8L', [0x2f, ...le((w - 1) | ((h - 1) << 14), 4), 0]);
const vp8 = (w, h) => chunk('VP8 ', [0, 0, 0, 0x9d, 0x01, 0x2a, ...le(w, 2), ...le(h, 2), 0, 0]);
const vp8x = (w, h, flags = 0) => chunk('VP8X', [flags, 0, 0, 0, ...le(w - 1, 3), ...le(h - 1, 3)]);

const tag = (bytes, w, h, m = 'image/jpeg') => ({ m, w, h, b: Buffer.from(bytes).toString('base64') });
const good = tag(jpg(192, 128), 192, 128);
const urlOf = (t) => `data:${t.m};base64,${t.b}`;

test('a JPEG or WebP thumbnail within the bounds is drawn from its own bytes', () => {
  assert.deepEqual(thumbOf(good, GROUP_THUMB), { url: urlOf(good), w: 192, h: 128 });
  for (const [name, bytes] of Object.entries({ lossless: riff(vp8l(100, 50)), lossy: riff(vp8(100, 50)), extended: riff(vp8x(100, 50), vp8(100, 50)) })) {
    const t = tag(bytes, 100, 50, 'image/webp');
    assert.deepEqual(thumbOf(t, GROUP_THUMB), { url: urlOf(t), w: 100, h: 50 }, name);
  }
});

test('what is not such a picture is dropped without a word', () => {
  const svg = Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>');
  const html = Buffer.from('<img src=x onerror=alert(1)>');
  const png = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13]);
  const bad = {
    'svg by its name': tag(svg, 10, 10, 'image/svg+xml'),
    'svg called a JPEG': tag(svg, 10, 10),
    'html called a WebP': tag(html, 10, 10, 'image/webp'),
    png: tag(png, 10, 10, 'image/png'),
    'a JPEG called a WebP': tag(jpg(10, 10), 10, 10, 'image/webp'),
    'larger than it says': tag(jpg(4000, 3000), 192, 128),
    'says another size': tag(jpg(100, 50), 50, 100),
    'a side over 192': tag(jpg(193, 10), 193, 10),
    'no height': tag(jpg(10, 0), 10, 0),
    'two frames': tag(jpg(10, 10, { before: sof(3000, 3000, 0xc2) }), 10, 10),
    'no frame': tag([0xff, 0xd8, 0xff, 0xd9], 10, 10),
    'a header cut off': tag([0xff, 0xd8, 0xff, 0xc0, 0, 11, 8], 10, 10),
    'a huge WebP': tag(riff(vp8l(5000, 5000)), 100, 50, 'image/webp'),
    'a small canvas over a huge picture': tag(riff(vp8x(100, 50), vp8(5000, 5000)), 100, 50, 'image/webp'),
    animated: tag(riff(vp8x(100, 50, 2), chunk('ANIM', [0, 0, 0, 0, 0, 0]), vp8(100, 50)), 100, 50, 'image/webp'),
    'two pictures': tag(riff(vp8(100, 50), vp8(100, 50)), 100, 50, 'image/webp'),
    'a huge canvas over a small picture': tag(riff(vp8x(5000, 5000), vp8(100, 50)), 100, 50, 'image/webp'),
    'marked as animated': tag(riff(vp8x(100, 50, 2), vp8(100, 50)), 100, 50, 'image/webp'),
    'a chunk past the end': tag([...riff(vp8(100, 50)).subarray(0, 20)], 100, 50, 'image/webp'),
    'not base64': { ...good, b: good.b.slice(0, -4) + '"><x' },
    'no bytes': { ...good, b: '' },
    'bytes that are no string': { ...good, b: 5 },
  };
  for (const [name, t] of Object.entries(bad)) assert.equal(thumbOf(t, GROUP_THUMB), null, name);
  for (const t of [null, 'x', 7, []]) assert.equal(thumbOf(t, GROUP_THUMB), null);
});

test('a frame hidden behind FF 00 is not read past: the checker sees what a decoder would draw', () => {
  // 4888 bytes: after "FF 00" and a length, which a decoder does not skip, lies a frame of 12000 x 12000; a comment of
  // that frame covers the frame of 192 x 128 a reader of lengths would find
  const t = { m: 'image/jpeg', w: 192, h: 128, b: readFileSync(new URL('./fixtures/thumb-hidden-frame.b64', import.meta.url), 'utf8').trim() };
  assert.ok(Buffer.from(t.b, 'base64').length <= GROUP_THUMB);
  assert.equal(thumbOf(t, GROUP_THUMB), null);
  // and no marker below the frames is a segment with a length
  for (const mark of [0x00, 0x02, 0x4f, 0xbf]) assert.equal(thumbOf(tag(jpg(10, 10, { before: [0xff, mark, 0, 2] }), 10, 10), GROUP_THUMB), null, mark.toString(16));
  assert.ok(thumbOf(tag(jpg(10, 10, { before: [0xff, 0xff] }), 10, 10), GROUP_THUMB), 'fill bytes before a marker');
});

test('a thumbnail over the bound is dropped before it is decoded', () => {
  const at = (n) => tag(jpg(10, 10, { pad: n - jpg(10, 10).length }), 10, 10);
  assert.ok(thumbOf(at(GROUP_THUMB), GROUP_THUMB));
  assert.equal(thumbOf(at(GROUP_THUMB + 1), GROUP_THUMB), null);
  const real = globalThis.atob;
  let decoded = 0;
  globalThis.atob = (s) => { decoded++; return real(s); };
  try { assert.equal(thumbOf(at(1 << 20), GROUP_THUMB), null); } finally { globalThis.atob = real; }
  assert.equal(decoded, 0, 'a megabyte is not unpacked to be refused');
});

test('the metadata of a group file and of a direct album name their thumbnails', () => {
  assert.equal(fileThumb(JSON.stringify({ album: { id: 'a'.repeat(32), i: 0, n: 2 }, thumb: good })).url, urlOf(good));
  for (const meta of ['', 'not json', '{"thumb":null}', '{"tone":"whisper"}', 'null']) assert.equal(fileThumb(meta), null, meta);
  assert.deepEqual(dmThumbs(JSON.stringify({ thumb: [good, null, tag(jpg(10, 10), 11, 10)] }), 3).map((x) => x?.url || null), [urlOf(good), null, null]);
  assert.deepEqual(dmThumbs(JSON.stringify({ thumb: good }), 2), [null, null], 'not a list');
  const big = tag(jpg(10, 10, { pad: DM_THUMB }), 10, 10);
  assert.deepEqual(dmThumbs(JSON.stringify({ thumb: [big] }), 1), [null], 'each at most 3 KiB');
  const full = tag(jpg(10, 10, { pad: DM_THUMB - jpg(10, 10).length }), 10, 10);
  const many = dmThumbs(JSON.stringify({ thumb: new Array(12).fill(full) }), 12);
  assert.equal(many.filter(Boolean).length, DM_THUMBS / DM_THUMB, 'together at most 30 KiB');
});

// ---- the window -------------------------------------------------------------------------------------------------

const calls = [];
let attachments = async () => ({ media: [], files: [], links: [] });
const transfers = writable({});
let picture = () => new Promise(() => {});
const stubs = {
  '../../i18n/index.js': { t: writable((k) => k), lang: writable('ru'), tr: (k) => k },
  '../../stores/files.js': { transfers, accept: (id) => calls.push(['accept', id]), openFile: () => {}, progress: () => 0 },
  '../../stores/album.js': { openViewer: () => {}, pictureOf: (id) => { calls.push(['picture', id]); return picture(id); } },
  '../../album.js': rules,
  '../../thumb.js': thumbRules,
  '../../format.js': { bytes: String, short: String, when: String },
  './context.js': { useChat: () => ({ openMenu() {} }) },
  '../../api.js': { App: new Proxy({}, { get: (_, k) => async (...a) => (k === 'ChatAttachments' ? attachments(...a) : null) }), errText: String, copy: async () => true, openURL() {} },
  '../../platform.js': { offers: () => false },
  '../../stores/chats.js': { muted: writable(new Set()), loadChats: async () => {}, toggleMuted() {}, deleteContact() {}, blockPeer() {}, blockRequest() {}, unblockPeer() {} },
  '../../stores/call.store.js': { isCallActive: writable(false) },
  '../../stores/protocol.js': { isV2: writable(true) },
};
const chatStubs = {
  '../api.js': { App: new Proxy({}, { get: () => async () => [] }), on: () => () => {}, errText: (e, f) => f },
  '../album.js': rules,
  '../i18n/index.js': { t: writable((k) => k), tr: (k) => k },
  '../look/grouplook.js': { hasLookFile: () => false, withoutLookFiles: (x) => x },
};
globalThis.__stub = (spec) => moduleOf(spec, chatStubs[spec] || stubs[spec] || {});

const { default: Grid } = await import('../src/lib/features/chat/AlbumGrid.svelte');
const chats = await import('../src/lib/stores/chats.js?stubbed');
const settle = async () => { for (let i = 0; i < 20; i++) await Promise.resolve(); flush(); };
afterEach(() => { unmountAll(); calls.length = 0; transfers.set({}); picture = () => new Promise(() => {}); });

const fid = (k) => String(k).padStart(32, '0');
const ID = 'a'.repeat(32);
const thumbs = [tag(jpg(192, 128), 192, 128), tag(jpg(64, 64), 64, 64)];
const groupAlbum = () => rules.collapse([0, 1].map((i) => ({ id: 'p' + i, mine: false, sender: 'bob', deleted: false, reactions: [], text: `p${i}.jpg`,
  meta: JSON.stringify({ album: { id: ID, i, n: 2 }, thumb: thumbs[i] }), file: { fid: fid(i), name: `p${i}.jpg`, size: 10, mime: '' } }))).list[0];
const offered = (extra = {}) => Object.fromEntries([0, 1].map((i) => [fid(i), { id: fid(i), dir: 'in', group: 'g', state: 'offered', name: `p${i}.jpg`, size: 10, ...extra }]));
const shown = (target) => byTag(target, 'img').map((e) => e.attrs.src ?? e.src);

test('a grid draws the thumbnails of a group album before anything is fetched', async () => {
  transfers.set(offered());
  const { target } = mount(Grid, { m: groupAlbum(), conv: { id: 'c', kind: 'group' } });
  await settle();
  assert.deepEqual(shown(target), thumbs.map(urlOf));
  assert.deepEqual(calls, [], 'drawing fetches nothing');
});

test('a picture that is here shows its thumbnail until the whole one is read', async () => {
  transfers.set(offered({ state: 'done' }));
  let give;
  picture = (id) => (id === fid(0) ? new Promise((r) => { give = r; }) : Promise.resolve(''));
  const { target } = mount(Grid, { m: groupAlbum(), conv: { id: 'c', kind: 'group' } });
  await settle();
  assert.deepEqual(shown(target), thumbs.map(urlOf), 'waiting, and one that cannot be read');
  give('data:image/png;base64,FULL');
  await settle();
  assert.deepEqual(shown(target), ['data:image/png;base64,FULL', urlOf(thumbs[1])]);
});

test('a grid of a direct chat draws the thumbnails of the album message', async () => {
  const [m] = rules.collapse([{ id: 'd', mine: false, deleted: false, reactions: [], text: 'x', file: null,
    meta: JSON.stringify({ album: { fids: [fid(0), fid(1)] }, thumb: [null, thumbs[1]] }) }]).list;
  const { target } = mount(Grid, { m, conv: { id: 'c', kind: 'direct', peerId: 'bobnode' } });
  await settle();
  assert.deepEqual(shown(target), [urlOf(thumbs[1])]);
  assert.equal(byClass(target, 'stub').length, 1, 'the one without keeps its tile');
});

test('a single file of a group shows the thumbnail of its metadata, and only a picture or a video has one', () => {
  const core = (name, thumb) => ({ id: 'm', author: 'a', text: name, metadata: JSON.stringify({ thumb }), file: { id: fid(1), name, size: 9 } });
  const f = chats.norm(core('p.jpg', good)).file;
  assert.deepEqual([f.thumb, f.w, f.h], [urlOf(good), 192, 128]);
  assert.equal(chats.norm(core('p.jpg', tag(Buffer.from('<svg/>'), 1, 1))).file.thumb, '');
  assert.equal(chats.norm(core('setup.exe', good)).file.thumb, '');
  // the older keys of a file are held to the same rule
  const old = chats.norm({ id: 'm', author: 'a', text: 'p.jpg', file: { id: fid(1), name: 'p.jpg', size: 9, thumb: Buffer.from('<svg/>').toString('base64'), w: 5, h: 5 } }).file;
  assert.equal(old.thumb, '');
});

test('the media tab of a profile holds its thumbnails to the same rule', async () => {
  const svg = Buffer.from('<svg/>').toString('base64');
  const row = (id, extra) => ({ id, ts: 1, file: { id: fid(1), name: id + '.jpg', size: 9 }, ...extra });
  const media = [
    row('new', { metadata: JSON.stringify({ thumb: good }) }),
    row('older', { file: { id: fid(2), name: 'older.jpg', size: 9, thumb: thumbs[1].b, w: 64, h: 64 } }),
    row('bad', { file: { id: fid(3), name: 'bad.jpg', size: 9, thumb: svg, w: 5, h: 5 } }),
    row('huge', { file: { id: fid(4), name: 'huge.jpg', size: 9, thumb: Buffer.from(jpg(4000, 3000)).toString('base64'), w: 192, h: 128 } }),
  ];
  attachments = async () => ({ media, files: [], links: [] });
  const { default: Profile } = await import('../src/lib/features/chat/ContactProfile.svelte');
  const { target } = mount(Profile, { conv: { id: 'c', kind: 'direct', ref: {}, peerId: 'bobnode', pubKey: 'bob', name: 'Боб', avatar: '', can: {}, request: false } });
  await settle();
  assert.deepEqual(shown(target), [urlOf(good), urlOf(thumbs[1])]);
  assert.equal(byClass(target, 'tile').length, 4, 'one without a thumbnail keeps its tile');
});

// ---- the layout -------------------------------------------------------------------------------------------------

test('every picture of an album has a tile: rows of three, with one or two larger ones first', async () => {
  const spans = { 1: [6], 2: [3, 3], 3: [6, 3, 3], 4: [3, 3, 3, 3], 5: [3, 3, 2, 2, 2], 6: [2, 2, 2, 2, 2, 2], 7: [6, 2, 2, 2, 2, 2, 2], 9: new Array(9).fill(2), 10: [6, ...new Array(9).fill(2)] };
  for (const [n, want] of Object.entries(spans)) assert.deepEqual(rules.layout(Number(n)), want, n);
  for (const n of [2, 4, 7, 10]) {
    const m = { mine: false, album: { direct: false, items: Array.from({ length: n }, (_, i) => ({ fid: fid(i), name: 'p.jpg', size: 1, msg: null })) } };
    const { target } = mount(Grid, { m, conv: { id: 'c', kind: 'group' } });
    const tiles = byClass(target, 'tile');
    assert.deepEqual(tiles.map((e) => [...e.cls].find((c) => /^span\d$/.test(c))), spans[n].map((s) => 'span' + s), String(n));
    assert.equal(byClass(target, 'more-n').length, 0);
    unmountAll();
  }
});
