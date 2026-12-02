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
        GetGroupLookFile: async (g, fid) => { calls.push(['GetGroupLookFile', g, fid]); if (bridge.failGet || !bridge.files[fid]) throw new Error('no file'); return bridge.files[fid]; },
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
const fileOf = (p, media) => Buffer.from(P.packFile(p, media)).toString('base64');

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

test('mediaFromFile: the media of a zone is taken only from a good file; otherwise that zone is the theme (never throws)', () => {
  const p = withImage();
  const ok = G.mediaFromFile(p, Buffer.from(fileOf(p, { chat: PNG }), 'base64').toString());
  assert.equal(ok.preset.look.zones.zones.chat.type, 'image');
  assert.deepEqual([...ok.media.chat], [...PNG]);
  for (const bad of ['', 'garbage', '{}', null, undefined, 42]) {
    const r = G.mediaFromFile(p, bad);
    assert.equal(r.preset.look.zones.zones.chat.type, 'theme', String(bad).slice(0, 10));
    assert.deepEqual(r.media, {});
  }
  const exe = JSON.parse(P.packFile(p, { chat: PNG }));
  exe.media.chat.data = Buffer.from([0x4d, 0x5a, 0x90, 0, 3, 0, 0, 0, 0, 0, 0, 0]).toString('base64');
  assert.equal(G.mediaFromFile(p, JSON.stringify(exe)).preset.look.zones.zones.chat.type, 'theme', 'an exe is not a picture');
  const video = mk({ zones: { ...ZONES_DEFAULT, zones: { ...ZONES_DEFAULT.zones, chat: zone({ type: 'video', name: 'a.mp4' }) } } });
  assert.equal(G.mediaFromFile(video, P.packFile(video, { chat: MP4 })).preset.look.zones.zones.chat.type, 'video');
  assert.equal(G.mediaFromFile(video, P.packFile(withImage(), { chat: PNG })).preset.look.zones.zones.chat.type, 'theme', 'a picture file where the preset says video');
  const big = new Uint8Array(26 * 1024 * 1024); big.set(PNG);
  assert.equal(G.mediaFromFile(p, JSON.stringify({ ...JSON.parse(P.packFile(p, { chat: PNG })), pad: 'x'.repeat(1) }) + ' '.repeat(40 * 1024 * 1024)).preset.look.zones.zones.chat.type, 'theme', 'over the size');
  assert.equal(G.mediaFromFile(mk(), 'whatever').preset.look.skin, 'forest', 'no media zone: the preset as it is');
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
  bridge.files['a'.repeat(32)] = fileOf(p, { chat: PNG });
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
  bridge.files['c'.repeat(32)] = b64(new TextEncoder().encode('not a preset file'));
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
