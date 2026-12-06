import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { withFiles } from '../src/lib/dmfiles.js';

// E19-PHONE-FILE-CARD-1: a file offered in a direct chat has its card in the feed, as a message of the log has.

const peer = 'aa'.repeat(32);
const x = (id, over = {}) => ({ id, peer, dir: 'in', name: id + '.bin', size: 5, mime: 'application/octet-stream', state: 'offered', created: 1000, ...over });
const msg = (id, ts, over = {}) => ({ id, ts, mine: false, text: id, ...over });

test('each file of the chat is a card among the messages, in time order', () => {
  const rows = [msg('m1', 500), msg('m2', 1500)];
  const got = withFiles(rows, { a: x('a'), b: x('b', { dir: 'out', created: 2000 }) }, peer);
  assert.deepEqual(got.map((m) => m.id), ['m1', 'xfer:a', 'm2', 'xfer:b']);
  const [a, b] = [got[1], got[3]];
  assert.equal(a.file.fid, 'a');
  assert.equal(a.file.name, 'a.bin');
  assert.equal(a.file.size, 5);
  assert.equal(a.mine, false);
  assert.equal(b.mine, true);
  assert.equal(b.ts, 2000);
  assert.equal(a.sender, peer);
  assert.deepEqual(a.reactions, []);
  assert.deepEqual(a.can, {});
  assert.equal(rows.length, 2, 'the rows given are not changed');
});

test('what is not a plain file of this chat is not a card', () => {
  const rows = [msg('m1', 500, { file: { fid: 'have' } })];
  const got = withFiles(rows, {
    other: x('other', { peer: 'bb'.repeat(32) }),
    group: x('group', { group: 'g1' }),
    note: x('note', { voiceNote: true }),
    have: x('have'),
    mine: x('mine'),
  }, peer);
  assert.deepEqual(got.map((m) => m.id), ['m1', 'xfer:mine']);
});

test('the pictures of an album of the chat are in its grid, not cards of their own', () => {
  const album = msg('m2', 1500, { album: { direct: true, items: [{ fid: 'p1' }, { fid: 'p2' }] } });
  const got = withFiles([msg('m1', 500), album], { p1: x('p1'), p2: x('p2'), p3: x('p3') }, peer);
  assert.deepEqual(got.map((m) => m.id), ['m1', 'xfer:p3', 'm2']);
});

test('the window draws the cards of the files in a direct chat', () => {
  const list = readFileSync(new URL('../src/lib/features/chat/MessageList.svelte', import.meta.url), 'utf8');
  assert.match(list, /withFiles\(/);
  assert.match(list, /from '..\/..\/dmfiles.js'/);
});
