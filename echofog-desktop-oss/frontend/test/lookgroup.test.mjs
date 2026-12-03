import { test } from 'node:test';
import assert from 'node:assert/strict';

// PRESET-2-UI: the look of a group. Stubs of the storage and of the bridge to the core stand before the modules are loaded.
const mem = new Map();
globalThis.localStorage = { getItem: (k) => (mem.has(k) ? mem.get(k) : null), setItem: (k, v) => mem.set(k, String(v)), removeItem: (k) => mem.delete(k) };
const calls = [];
const bridge = { published: { preset: '', fid: '' }, files: {}, failPut: false, failGet: false };
globalThis.window = {
  go: {
    main: {
      App: {
        SetGroupLook: async (g, preset, fid) => { calls.push(['SetGroupLook', g, preset, fid]); bridge.published = { preset, fid }; },
        GroupLook: async (g) => { calls.push(['GroupLook', g]); return { ...bridge.published, by: 'ab', at: 1 }; },
        PutGroupLookFile: async (g, name, b64) => { calls.push(['PutGroupLookFile', g, name, b64.length]); if (bridge.failPut) throw new Error('nope'); const fid = 'f'.repeat(32); bridge.files[fid] = b64; return fid; },
        GetGroupLookFile: async (g, fid) => { calls.push(['GetGroupLookFile', g, fid]); if (bridge.failGet || !(fid in bridge.files)) throw new Error('no file'); return bridge.files[fid]; },
      },
    },
  },
};

const G = await import('../src/lib/look/grouplook.js');
const P = await import('../src/lib/look/presets.js');
const S = await import('../src/lib/stores/grouplook.js');
const { get } = await import('svelte/store');
const { skin } = await import('../src/lib/stores/skin.js');
const { zones } = await import('../src/lib/stores/zones.js');
const { look } = await import('../src/lib/stores/look.js');
const { getBg } = await import('../src/lib/bgfiles.js');
const { LOOK_DEFAULT } = await import('../src/lib/stores/look.js');
const { ZONES_DEFAULT } = await import('../src/lib/stores/zones.js');

const zone = (o = {}) => ({ type: 'theme', color: '#1a1a2e', name: '', scene: '', dim: 25, blur: 0, ...o });
const st = (o = {}) => ({ skin: 'forest', theme: 'dark', accent: '#ff8800', fx: true, msg: { ...LOOK_DEFAULT, shape: 'round' }, zones: { ...ZONES_DEFAULT, float: true }, ...o });
const mk = (o) => P.makePreset('Group look', st(o));
const PNG = Uint8Array.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3, 4]);
const MP4 = Uint8Array.from([0, 0, 0, 0x18, 0x66, 0x74, 0x79, 0x70, 0x69, 0x73, 0x6f, 0x6d, 0, 0, 0, 0]);
const withImage = () => mk({ zones: { ...ZONES_DEFAULT, zones: { ...ZONES_DEFAULT.zones, chat: zone({ type: 'image', name: 'a.png' }) } } });
const b64 = (bytes) => Buffer.from(bytes).toString('base64');

test('limits: the body of a preset is at most 32 KiB, the fid is 32 hex or empty', () => {
  assert.equal(G.GROUP_LOOK_MAX, 32 * 1024);
  const p = mk();
  assert.equal(G.bodyOf(p), JSON.stringify(p));
  const fat = { ...p, name: 'x', look: { ...p.look, junk: 'x'.repeat(40000) } };
  assert.throws(() => G.bodyOf(fat), /big|limit|32/i);
  assert.ok(G.fidOk('') && G.fidOk('a'.repeat(32)));
  for (const bad of ['a'.repeat(31), 'g'.repeat(32), 'A'.repeat(32), '../x', 5, null]) assert.ok(!G.fidOk(bad), String(bad));
});

test('parseGroupLook: a body from the network goes through validatePreset; garbage, oversize and foreign versions are nothing', () => {
  const p = mk();
  assert.deepEqual(G.parseGroupLook(JSON.stringify(p)), p);
  for (const bad of ['', 'x', '{', '[]', 'null', '{"v":9,"name":"x","look":{}}', JSON.stringify({ ...p, look: 7 }).replace('"look":7', '"nolook":7'), 'x'.repeat(40000), JSON.stringify({ v: 1, name: 'x', look: {}, pad: 'x'.repeat(40000) })]) {
    assert.equal(G.parseGroupLook(bad), null, bad.slice(0, 30));
  }
  const dirty = G.parseGroupLook(JSON.stringify({ v: 1, name: '<img onerror=1>', look: { skin: 'nope', accent: 'url(x)', zones: { zones: { all: { type: 'scene', scene: '../x' } } } }, css: 'x{}' }));
  assert.equal(dirty.look.skin, 'default');
  assert.equal(dirty.look.accent, '');
  assert.equal(dirty.look.zones.zones.all.type, 'theme');
  assert.ok(!/[<>]/.test(dirty.name));
});

test('mediaFromBytes: the file of the look is the bytes of the one media zone; bad bytes make that zone the theme (never throws)', () => {
  const p = withImage();
  const ok = G.mediaFromBytes(p, PNG);
  assert.equal(ok.preset.look.zones.zones.chat.type, 'image');
  assert.deepEqual([...ok.media.chat], [...PNG]);
  for (const bad of [null, undefined, new Uint8Array(0), 'garbage', 42, Uint8Array.from([0x4d, 0x5a, 0x90, 0, 3, 0, 0, 0, 0, 0, 0, 0])]) {
    const r = G.mediaFromBytes(p, bad);
    assert.equal(r.preset.look.zones.zones.chat.type, 'theme', String(bad).slice(0, 10));
    assert.deepEqual(r.media, {});
  }
  const video = mk({ zones: { ...ZONES_DEFAULT, zones: { ...ZONES_DEFAULT.zones, chat: zone({ type: 'video', name: 'a.mp4' }) } } });
  assert.equal(G.mediaFromBytes(video, MP4).preset.look.zones.zones.chat.type, 'video');
  assert.equal(G.mediaFromBytes(video, PNG).preset.look.zones.zones.chat.type, 'theme', 'a picture where the preset says video');
  const big = new Uint8Array(26 * 1024 * 1024); big.set(PNG);
  assert.equal(G.mediaFromBytes(p, big).preset.look.zones.zones.chat.type, 'theme', 'over the size');
  assert.equal(G.mediaFromBytes(mk(), PNG).preset.look.skin, 'forest', 'no media zone: the preset as it is');
  // one file: of two media zones only the first keeps it
  const two = mk({ zones: { ...ZONES_DEFAULT, zones: { ...ZONES_DEFAULT.zones, list: zone({ type: 'image', name: 'l.png' }), chat: zone({ type: 'image', name: 'a.png' }) } } });
  const r2 = G.mediaFromBytes(two, PNG);
  assert.deepEqual(Object.keys(r2.media), ['list']);
  assert.equal(r2.preset.look.zones.zones.chat.type, 'theme');
});

test('the file of a look hides in the feed: group-look.<ext> with the 12 hex of the core is a look file, a plain group-look.png is not', () => {
  assert.equal(G.lookFileName(PNG), 'group-look.png');
  assert.equal(G.lookFileName(MP4), 'group-look.mp4');
  assert.equal(G.isLookFile('0123456789ab-group-look.png'), true);
  assert.equal(G.isLookFile('0123456789ab-group-look.mp4'), true);
  for (const name of ['group-look.png', 'my-group-look.png', '0123456789ab-group-look.exe', '0123456789AB-group-look.png', '0123456789ab-group-look.png.exe', '', null, undefined]) assert.equal(G.isLookFile(name), false, String(name));
});

test('chooseLook: a group look acts only for the open group, when shown, and when it has a preset', () => {
  const e = { preset: mk(), media: {} };
  const looks = { g1: e, g2: null };
  assert.equal(G.chooseLook({ groupId: 'g1', enabled: true, looks }), e);
  assert.equal(G.chooseLook({ groupId: 'g1', enabled: false, looks }), null, 'switch off');
  assert.equal(G.chooseLook({ groupId: 'g2', enabled: true, looks }), null, 'a group without a look');
  assert.equal(G.chooseLook({ groupId: '', enabled: true, looks }), null, 'outside a group');
  assert.equal(G.chooseLook({ groupId: 'zz', enabled: true, looks }), null, 'unknown group');
});

test('the switch "Show looks of groups" is on by default and remembered', () => {
  assert.equal(get(S.showGroupLooks), true);
  S.showGroupLooks.set(false);
  assert.equal(mem.get('echofog.showGroupLooks'), 'off');
  S.showGroupLooks.set(true);
  assert.equal(mem.has('echofog.showGroupLooks'), false, 'the default is not stored');
});

test('applying: the group look shows in the open group and goes away outside; the own look is not written over', async () => {
  skin.set('cosmos');
  zones.update((z) => ({ ...z, float: false }));
  const ownSkin = mem.get('echofog.skin');
  const ownZones = mem.get('echofog.zones');
  const ownLook = mem.get('echofog.look') || null;
  S.groupLooks.set({ g1: { preset: mk(), media: {} } });
  S.showGroupLooks.set(true);
  assert.equal(await S.syncGroupLook('g1'), 'applied');
  assert.equal(get(skin), 'forest');
  assert.equal(get(zones).float, true);
  assert.equal(get(look).shape, 'round');
  assert.equal(mem.get('echofog.skin'), ownSkin, 'the saved own theme is untouched');
  assert.equal(mem.get('echofog.zones'), ownZones, 'the saved own windows are untouched');
  assert.equal(mem.get('echofog.look') || null, ownLook, 'the saved own look of messages is untouched');
  assert.equal(await S.syncGroupLook('g1'), 'same', 'again: nothing');
  assert.equal(await S.syncGroupLook(''), 'left');
  assert.equal(get(skin), 'cosmos', 'outside the group: the own look back');
  assert.equal(get(zones).float, false);
  assert.equal(mem.get('echofog.skin'), ownSkin);
  assert.equal(await S.syncGroupLook(''), 'same');
});

test('from one group to another the own look stays what it was; the switch off takes the group look away at once', async () => {
  skin.set('midnight');
  S.groupLooks.set({ g1: { preset: mk({ skin: 'forest' }), media: {} }, g2: { preset: mk({ skin: 'sakura' }), media: {} } });
  await S.syncGroupLook('g1');
  assert.equal(get(skin), 'forest');
  assert.equal(await S.syncGroupLook('g2'), 'applied');
  assert.equal(get(skin), 'sakura');
  S.showGroupLooks.set(false);
  assert.equal(await S.syncGroupLook('g2'), 'left');
  assert.equal(get(skin), 'midnight', 'the own look, not the first group');
  S.showGroupLooks.set(true);
  assert.equal(await S.syncGroupLook('g2'), 'applied');
  assert.equal(await S.syncGroupLook(''), 'left');
  assert.equal(get(skin), 'midnight');
  assert.equal(mem.get('echofog.skin'), 'midnight');
});

test('the media of a group look is held in memory for the windows and never written over the own files', async () => {
  S.groupLooks.set({ g1: { preset: withImage(), media: { chat: new Blob([PNG], { type: 'image/png' }) } } });
  await S.syncGroupLook('g1');
  const b = await getBg('chat');
  assert.ok(b && b.size === PNG.length, 'the layer reads the group file');
  await S.syncGroupLook('');
  assert.equal(await getBg('chat'), undefined, 'outside the group the layer reads its own (here none)');
});

test('loading: the look of a group comes from the core; a bad body, a missing or bad file is the own look with no error', async () => {
  calls.length = 0;
  bridge.published = { preset: JSON.stringify(mk()), fid: '' };
  await S.loadGroupLook('g1');
  assert.deepEqual(calls[0], ['GroupLook', 'g1']);
  assert.equal(get(S.groupLooks).g1.preset.look.skin, 'forest');
  bridge.published = { preset: '', fid: '' };
  await S.loadGroupLook('g1');
  assert.equal(get(S.groupLooks).g1, null, 'no look: nothing');
  bridge.published = { preset: 'not json', fid: '' };
  await S.loadGroupLook('g1');
  assert.equal(get(S.groupLooks).g1, null, 'a bad body: nothing, no throw');
  // media: a good file
  const p = withImage();
  bridge.files['a'.repeat(32)] = b64(PNG);
  bridge.published = { preset: JSON.stringify(p), fid: 'a'.repeat(32) };
  await S.loadGroupLook('g1');
  assert.equal(get(S.groupLooks).g1.preset.look.zones.zones.chat.type, 'image');
  assert.ok(get(S.groupLooks).g1.media.chat);
  // media: the file is not in the group, the fid is junk, the file is bad
  for (const fid of ['b'.repeat(32), 'zzz', '']) {
    bridge.published = { preset: JSON.stringify(p), fid };
    await S.loadGroupLook('g1');
    const e = get(S.groupLooks).g1;
    assert.equal(e.preset.look.zones.zones.chat.type, 'theme', 'fid ' + fid.slice(0, 4));
    assert.equal(e.preset.look.skin, 'forest', 'the rest of the look still applies');
  }
  bridge.files['c'.repeat(32)] = b64(new TextEncoder().encode('not a picture at all'));
  bridge.published = { preset: JSON.stringify(p), fid: 'c'.repeat(32) };
  await S.loadGroupLook('g1');
  assert.equal(get(S.groupLooks).g1.preset.look.zones.zones.chat.type, 'theme');
  bridge.failGet = true;
  bridge.published = { preset: JSON.stringify(p), fid: 'a'.repeat(32) };
  await S.loadGroupLook('g1');
  assert.equal(get(S.groupLooks).g1.preset.look.zones.zones.chat.type, 'theme', 'the core failed: no media');
  bridge.failGet = false;
});

test('publishing: the preset goes with its media as a file of the group; with no way to send the file it goes without media; withdraw sends an empty preset', async () => {
  calls.length = 0;
  await S.publishGroupLook('g1', mk());
  assert.deepEqual(calls.map((c) => c[0]), ['SetGroupLook']);
  assert.equal(calls[0][1], 'g1');
  assert.equal(calls[0][2], JSON.stringify(mk()));
  assert.equal(calls[0][3], '', 'no media: no fid');
  // with media: a file is put in the group first, its fid goes with the preset
  calls.length = 0;
  const p = withImage();
  await S.publishGroupLook('g1', p, { chat: PNG });
  assert.deepEqual(calls.map((c) => c[0]), ['PutGroupLookFile', 'SetGroupLook']);
  assert.equal(calls[1][3], 'f'.repeat(32));
  assert.ok(G.parseGroupLook(calls[1][2]).look.zones.zones.chat.type === 'image');
  // the file cannot be put: the look goes without media, no error
  bridge.failPut = true;
  calls.length = 0;
  await S.publishGroupLook('g1', p, { chat: PNG });
  assert.equal(calls[calls.length - 1][0], 'SetGroupLook');
  assert.equal(calls[calls.length - 1][3], '');
  assert.equal(G.parseGroupLook(calls[calls.length - 1][2]).look.zones.zones.chat.type, 'theme');
  bridge.failPut = false;
  // too big a media file: refused before anything is sent
  calls.length = 0;
  const big = new Uint8Array(26 * 1024 * 1024); big.set(PNG);
  await assert.rejects(() => S.publishGroupLook('g1', p, { chat: big }), /big|limit|25/i);
  assert.equal(calls.length, 0);
  // an exe as a picture: refused
  await assert.rejects(() => S.publishGroupLook('g1', p, { chat: Uint8Array.from([0x4d, 0x5a, 0x90, 0, 3, 0, 0, 0, 0, 0, 0, 0]) }), /signature|type/i);
  assert.equal(calls.length, 0);
  // withdraw
  await S.withdrawGroupLook('g1');
  assert.deepEqual(calls[0], ['SetGroupLook', 'g1', '', '']);
});

test('"save to myself": the group look becomes an own preset (with its media), and the own list limit holds', async () => {
  S.groupLooks.set({ g1: { preset: mk({ skin: 'sakura' }), media: {} } });
  const { ownPresets } = await import('../src/lib/stores/presets.js');
  ownPresets.set([]);
  const e = await S.saveGroupLookToSelf('g1');
  assert.equal(get(ownPresets).length, 1);
  assert.equal(get(ownPresets)[0].preset.look.skin, 'sakura');
  assert.equal(e.id, get(ownPresets)[0].id);
  S.groupLooks.set({});
  await assert.rejects(() => S.saveGroupLookToSelf('g1'), /no look/i);
  S.groupLooks.set({ g1: { preset: mk(), media: {} } });
  ownPresets.set(Array.from({ length: 20 }, (_, i) => ({ id: 'i' + i, preset: mk() })));
  await assert.rejects(() => S.saveGroupLookToSelf('g1'), /20|limit/i);
});

test('"Change my own": while a group look acts the panel takes no edits; set aside, the edit is saved to the own look and stays until the group is left', async () => {
  const { rd } = await import('./colorlab.mjs');
  bridge.published = { preset: G.bodyOf(mk({ skin: 'forest' })), fid: '' };
  await S.loadGroupLook('g9');
  skin.set('graphite');
  assert.equal(await S.syncGroupLook('g9'), 'applied');
  assert.equal(get(S.groupLookActive), true, 'the panel shows the note and locks the edits');
  skin.set('midnight');
  assert.equal(mem.get('echofog.skin') === 'midnight', false, 'an edit under the group look is not saved');
  await S.editOwnLook();
  assert.equal(get(S.groupLookActive), false);
  assert.equal(get(skin), 'graphite', 'the own look is back');
  skin.set('midnight');
  assert.equal(mem.get('echofog.skin'), 'midnight', 'an edit with the group look set aside is saved');
  assert.equal(await S.syncGroupLook('g9'), 'same', 'the group look stays set aside while the group is open');
  assert.equal(get(skin), 'midnight');
  assert.equal(await S.syncGroupLook(''), 'same');
  assert.equal(await S.syncGroupLook('g9'), 'applied', 'after leaving the group it acts again');
  await S.syncGroupLook('');
  const src = rd('../src/lib/features/look/LookPanel.svelte');
  assert.match(src, /inert=\{\$groupLookActive \|\| undefined\}/, 'the edits are locked while the look of the group acts');
  assert.match(src, /editOwnLook/);
});

test('a file not yet come (the core answers an empty text) shows the look without it; a publish names the file group-look.<ext>; two media zones are refused', async () => {
  const p = withImage();
  bridge.files['d'.repeat(32)] = '';
  bridge.published = { preset: JSON.stringify(p), fid: 'd'.repeat(32) };
  const e = await S.loadGroupLook('g1');
  assert.equal(e.preset.look.zones.zones.chat.type, 'theme');
  assert.equal(e.pending, true, 'it will ask again later');
  assert.equal(e.preset.look.skin, 'forest');
  calls.length = 0;
  await S.publishGroupLook('g1', p, { chat: PNG });
  assert.equal(calls[0][0], 'PutGroupLookFile');
  assert.equal(calls[0][2], 'group-look.png', 'strictly group-look.<ext>');
  const two = mk({ zones: { ...ZONES_DEFAULT, zones: { ...ZONES_DEFAULT.zones, list: zone({ type: 'image', name: 'l.png' }), chat: zone({ type: 'image', name: 'a.png' }) } } });
  calls.length = 0;
  await assert.rejects(() => S.publishGroupLook('g1', two, { list: PNG, chat: PNG }), /one picture or video/);
  assert.equal(calls.length, 0);
});

test('the feed, the files of a group and the search do not show the attachment of a look; a plain group-look.png is shown', async () => {
  const att = (name) => ({ id: name, text: name, file: { fid: 'f', name, size: 9, mime: 'image/png' } });
  const list = G.withoutLookFiles([att('0123456789ab-group-look.png'), att('group-look.png'), { id: 't', text: 'hi', file: null }, att('cat.png')]);
  assert.deepEqual(list.map((m) => m.id), ['group-look.png', 't', 'cat.png']);
  const { rd } = await import('./colorlab.mjs');
  const src = rd('../src/lib/stores/chats.js');
  for (const call of ['ChatThreads', 'ChatPins']) assert.ok(src.includes('shown(((await App.' + call + '('), call);
  assert.match(src, /shown\(\(ev\.messages \|\| \[\]\)\.map\(norm\)\)/, 'events of the open chat');
  assert.match(src, /messages\.set\(shown\(/, 'the feed');
  assert.match(src, /const older = shown\(/, 'older pages');
  assert.match(src, /m\.lookFile \? ''/, 'the last line of the chat list');
  assert.match(src, /lookFile: hasLookFile\(m\),/, 'norm marks the message, so the row of the list is empty');
  assert.equal(G.hasLookFile({ file: { name: '0123456789ab-group-look.png' } }), true);
  assert.equal(G.hasLookFile({ file: { name: 'group-look.png' } }), false);
  assert.equal(G.hasLookFile({ file: null }), false);
});

test('the six keys of the look in localStorage do not change while a group look acts or when it goes (theme, accent and effects too)', async () => {
  await S.syncGroupLook('');
  const { theme } = await import('../src/lib/stores/theme.js');
  const { accent } = await import('../src/lib/stores/accent.js');
  const { fxSwitch } = await import('../src/lib/stores/fx.js');
  skin.set('graphite'); theme.set('light'); accent.set('#2563eb'); fxSwitch.set(false);
  look.set({ ...LOOK_DEFAULT, shape: 'round' });
  zones.set({ ...ZONES_DEFAULT, float: true });
  const keys = ['echofog.skin', 'echofog.theme', 'echofog.accent', 'echofog.fx', 'echofog.look', 'echofog.zones'];
  const keysIn = () => Object.fromEntries(keys.map((k) => [k, mem.has(k) ? mem.get(k) : null]));
  const before = keysIn();
  for (const k of keys) assert.notEqual(before[k], null, k + ' is set by the own look');
  const group = P.makePreset('G', { skin: 'forest', theme: 'dark', accent: '#ff8800', fx: true, msg: { ...LOOK_DEFAULT }, zones: { ...ZONES_DEFAULT } });
  bridge.published = { preset: G.bodyOf(group), fid: '' };
  await S.loadGroupLook('gk');
  assert.equal(await S.syncGroupLook('gk'), 'applied');
  assert.equal(get(skin), 'forest');
  assert.equal(get(theme), 'dark');
  assert.equal(get(accent), '#ff8800');
  assert.equal(get(fxSwitch), true);
  assert.deepEqual(keysIn(), before, 'nothing of the group look is written');
  assert.equal(await S.syncGroupLook(''), 'left');
  assert.deepEqual(keysIn(), before, 'and leaving writes the same own look back');
  assert.equal(get(theme), 'light');
  assert.equal(get(fxSwitch), false);
  for (const f of ['skin', 'theme', 'accent', 'fx', 'look', 'zones']) {
    const { rd } = await import('./colorlab.mjs');
    assert.match(rd('../src/lib/stores/' + f + '.js'), /isOverlay\(\)/, f + '.js has the guard');
  }
});

test('a file that does not come is asked for again after 3, 6, 12 ... seconds, at most 6 times; a file that came resets the count', async () => {
  const real = globalThis.setTimeout;
  const delays = [];
  globalThis.setTimeout = (fn, ms) => { delays.push(ms); return { unref() {} }; };
  try {
    const p = withImage();
    bridge.files['e'.repeat(32)] = '';
    bridge.published = { preset: JSON.stringify(p), fid: 'e'.repeat(32) };
    for (let i = 0; i < 9; i++) await S.loadGroupLook('gr');
    assert.deepEqual(delays, [3000, 6000, 12000, 24000, 48000, 96000], 'six asks, each twice as late');
    bridge.files['e'.repeat(32)] = b64(PNG);
    await S.loadGroupLook('gr');
    assert.equal(get(S.groupLooks).gr.pending, false);
    bridge.files['e'.repeat(32)] = '';
    delays.length = 0;
    await S.loadGroupLook('gr');
    assert.deepEqual(delays, [3000], 'after a success the count starts again');
  } finally { globalThis.setTimeout = real; }
});

test('a silent attachment is hidden by the mark of the core, whatever its name; a plain one with a look-like name is shown; the name is only the fallback', () => {
  const f = (name) => ({ name });
  assert.equal(G.hasLookFile({ silent: true, file: f('anything.png') }), true, 'marked: hidden by the mark');
  assert.equal(G.hasLookFile({ silent: true, file: null }), false, 'a mark with no file is nothing to hide');
  assert.equal(G.hasLookFile({ silent: false, file: f('0123456789ab-group-look.png') }), false, 'the core says plain: shown, even with this name');
  assert.equal(G.hasLookFile({ file: f('0123456789ab-group-look.png') }), true, 'no mark: the name decides');
  assert.equal(G.hasLookFile({ file: f('group-look.png') }), false);
  const list = [
    { id: 'a', lookFile: true, file: f('x.png') },
    { id: 'b', lookFile: false, file: f('0123456789ab-group-look.png') },
    { id: 'c', file: f('0123456789ab-group-look.png') },
    { id: 'd', file: f('group-look.png') },
  ];
  assert.deepEqual(G.withoutLookFiles(list).map((m) => m.id), ['b', 'd']);
});

test('norm() marks a message from the mark of the core; the chat row is not moved by a silent message (the core keeps lastId and the time)', async () => {
  const { rd } = await import('./colorlab.mjs');
  const src = rd('../src/lib/stores/chats.js');
  assert.match(src, /lookFile: hasLookFile\(m\),/);
  assert.match(src, /lastId: d\.last \? d\.last\.id : ''/, 'the row takes its last message from the core, which skips a silent one');
  const models = rd('../wailsjs/go/models.ts');
  assert.match(models, /silent\?: boolean;/, 'the DTO has the mark');
});
