import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { collapse, dmTag, groupTag, isMedia, layout, makesAlbum, step } from '../src/lib/album.js';

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
const ID = 'a'.repeat(32);
const fid = (k) => String(k).repeat(32).slice(0, 32);

const item = (id, i, n, extra = {}) => ({
  id: 'm' + id + i, mine: false, sender: 'bob', ts: 1000 + i, deleted: false,
  meta: JSON.stringify({ album: { id, i, n } }),
  file: { fid: fid(i + 1), name: `p${i}.jpg`, size: 10 + i, mime: '' }, text: `p${i}.jpg`, ...extra,
});

test('neighbouring files of one author and one album are one message with a grid', () => {
  const first = item(ID, 0, 3, { text: 'с прогулки' });
  const { list, shownAs } = collapse([first, item(ID, 1, 3), item(ID, 2, 3), { id: 'x', mine: false, sender: 'bob', text: 'ещё', meta: '' }]);
  assert.deepEqual(list.map((m) => m.id), [first.id, 'x']);
  assert.equal(list[0].file, null);
  assert.equal(list[0].text, 'с прогулки', 'the caption');
  assert.deepEqual(list[0].album.items.map((x) => x.fid), [fid(1), fid(2), fid(3)]);
  assert.deepEqual(list[0].album.items.map((x) => x.msg.id), [first.id, 'm' + ID + '1', 'm' + ID + '2'], 'each tile keeps its message');
  assert.equal(shownAs['m' + ID + '2'], first.id, 'a jump to a hidden picture lands on the grid');
});

test('a first text equal to the file name is no caption', () => {
  assert.equal(collapse([item(ID, 0, 2), item(ID, 1, 2)]).list[0].text, '');
});

test('another author, another album, a gap or a repeated place do not join', () => {
  const other = 'b'.repeat(32);
  for (const [name, pair] of Object.entries({
    author: [item(ID, 0, 3), item(ID, 1, 3, { sender: 'carol' })],
    mine: [item(ID, 0, 3), item(ID, 1, 3, { mine: true, sender: '' })],
    album: [item(ID, 0, 3), item(other, 1, 3)],
    gap: [item(ID, 0, 3), { id: 't', sender: 'bob', mine: false, text: 'между', meta: '' }, item(ID, 1, 3)],
    place: [item(ID, 0, 3), item(ID, 0, 3, { id: 'again' })],
  })) {
    const { list } = collapse(pair);
    assert.equal(list.length, pair.length, name);
    assert.equal(list[0].album.items.length, 1, name);
  }
});

test('a tag that is not one leaves an ordinary file message', () => {
  const bad = [
    { id: ID, i: 3, n: 3 }, { id: ID, i: -1, n: 3 }, { id: ID, i: 0.5, n: 3 }, { id: ID, i: 0, n: 1 }, { id: ID, i: 0, n: 11 },
    { id: 'A'.repeat(32), i: 0, n: 2 }, { id: 'ab', i: 0, n: 2 },
  ];
  for (const album of bad) {
    const m = item(ID, 0, 2, { meta: JSON.stringify({ album }) });
    assert.equal(groupTag(m.meta), null, JSON.stringify(album));
    assert.deepEqual(collapse([m]).list[0], m, JSON.stringify(album));
  }
  assert.equal(groupTag('not json'), null);
  const noFile = item(ID, 0, 2, { file: null });
  assert.deepEqual(collapse([noFile]).list[0], noFile, 'a text with the tag is a text');
});

test('the message of a direct chat names its pictures', () => {
  const m = { id: 'd', mine: true, text: 'с прогулки', file: null, meta: JSON.stringify({ album: { fids: [fid(1), fid(2)] } }) };
  const [shown] = collapse([m]).list;
  assert.equal(shown.text, 'с прогулки');
  assert.deepEqual(shown.album.items.map((x) => x.fid), [fid(1), fid(2)]);
  assert.equal(shown.album.direct, true);
  assert.equal(collapse([{ ...m, text: 'Альбом: 2', meta: JSON.stringify({ album: { fids: [fid(1), fid(2)], nocap: true } }) }]).list[0].text, '');
  for (const fids of [[fid(1)], Array.from({ length: 11 }, (_, k) => String(k).padStart(32, '0')), [fid(1), fid(1)], [fid(1), '../x'], 'x']) {
    assert.equal(dmTag(JSON.stringify({ album: { fids } })), null, JSON.stringify(fids));
  }
});

test('the grid has a layout for one, two, three and more', () => {
  assert.deepEqual(layout(1), { kind: 'one', shown: 1, more: 0 });
  assert.deepEqual(layout(2), { kind: 'two', shown: 2, more: 0 });
  assert.deepEqual(layout(3), { kind: 'three', shown: 3, more: 0 });
  assert.deepEqual(layout(4), { kind: 'four', shown: 4, more: 0 });
  assert.deepEqual(layout(10), { kind: 'four', shown: 4, more: 6 });
});

test('paging stops at the ends', () => {
  assert.equal(step(0, -1, 3), 0);
  assert.equal(step(0, 1, 3), 1);
  assert.equal(step(2, 1, 3), 2);
});

test('only 2 to 10 pictures and videos make an album', () => {
  const f = (...names) => names.map((name) => ({ name }));
  assert.ok(isMedia('a.JPG') && isMedia('b.mp4') && !isMedia('c.pdf') && !isMedia('jpg'));
  assert.ok(makesAlbum(f('a.jpg', 'b.png')));
  assert.ok(!makesAlbum(f('a.jpg')));
  assert.ok(!makesAlbum(f('a.jpg', 'b.zip')));
  assert.ok(!makesAlbum(f(...Array(11).fill('a.jpg'))));
});

// ---- sending ----------------------------------------------------------------------------------------------------

const calls = [];
let picks = [];
const app = new Proxy({}, { get: (_, k) => async (...args) => {
  calls.push([k, ...args]);
  if (k === 'PickFiles' || k === 'OfferDroppedFiles') return picks;
  if (k === 'SendPickedFile' || k === 'PickAndSendFile') return { id: 't' + calls.length };
  return k === 'ListFileTransfers' ? [] : null;
} });
const of = (k) => calls.filter((c) => c[0] === k);
const picked = (...list) => list.map((name, i) => ({ token: 'k' + i, name, size: 1 }));
const dm = { id: 'd:bob', kind: 'direct', pubKey: 'bob', peerId: 'bobnode' };

test('several pictures chosen at once wait for one caption and go as one album', async () => {
  const { get } = await import('svelte/store');
  const { writable } = await import('svelte/store');
  const albumDraft = writable(null);
  const isV2 = writable(true);
  const stubs = {
    '../api.js': { App: app, on: () => () => {}, errText: (e) => String(e) },
    '../i18n/index.js': { tr: (k) => k },
    './dialog.js': { ask: async () => true },
    './protocol.js': { isV2 },
    './album.js': { albumDraft, clearAlbums: () => albumDraft.set(null) },
    '../album.js': { makesAlbum },
  };
  globalThis.__stub = (spec) => stubs[spec] || {};
  const files = await import('../src/lib/stores/files.js?stubbed');
  for (const send of [() => files.pickAndSend(dm), () => files.sendPaths(dm, ['x', 'y', 'z'])]) {
    calls.length = 0;
    picks = picked('a.jpg', 'b.jpg', 'c.mp4');
    await send();
    assert.equal(of('SendPickedFile').length + of('SendPickedAlbum').length, 0, 'nothing goes before the caption');
    assert.equal(get(albumDraft).files.length, 3);
    await files.sendAlbum(' с прогулки ');
    assert.deepEqual(of('SendPickedAlbum'), [['SendPickedAlbum', 'dm', 'bob', '', '', ['k0', 'k1', 'k2'], 'с прогулки']]);
    assert.equal(get(albumDraft), null);
  }
  // an album of a channel or a thread goes there
  calls.length = 0;
  picks = picked('a.jpg', 'b.jpg');
  await files.pickAndSend({ id: 'g:1', kind: 'group', groupId: 'g1' }, 'chan', 'root');
  await files.sendAlbum('');
  assert.deepEqual(of('PickFiles'), [['PickFiles', 'group', 'g1']]);
  assert.deepEqual(of('SendPickedAlbum'), [['SendPickedAlbum', 'group', 'g1', 'chan', 'root', ['k0', 'k1'], '']]);
  // anything else goes file by file, as before
  calls.length = 0;
  picks = picked('a.jpg', 'b.zip');
  await files.pickAndSend(dm);
  assert.equal(of('SendPickedFile').length, 2);
  assert.equal(get(albumDraft), null);
  // protocol 1 keeps its own dialog
  isV2.set(false);
  calls.length = 0;
  await files.pickAndSend(dm);
  assert.equal(of('PickAndSendFile').length, 1);
  assert.equal(of('PickFiles').length, 0);
});

test('the chat draws albums, and drawing a grid fetches nothing', () => {
  const list = src('features/chat/MessageList.svelte');
  assert.ok(list.includes('collapse($messages)'));
  const bubble = src('features/chat/MessageBubble.svelte');
  assert.ok(bubble.includes('<AlbumGrid'));
  const grid = src('features/chat/AlbumGrid.svelte');
  assert.ok(!grid.includes('accept('), 'a tile downloads nothing by being drawn');
  assert.ok(grid.includes('openViewer('));
  const viewer = src('features/chat/AlbumViewer.svelte');
  assert.ok(viewer.includes('accept('), 'opening a picture fetches it');
  assert.ok(viewer.includes('ArrowLeft') && viewer.includes('ArrowRight') && viewer.includes('Escape'));
  const shell = src('views/Shell.svelte');
  assert.ok(shell.includes('<AlbumCompose') && shell.includes('<AlbumViewer'));
});
