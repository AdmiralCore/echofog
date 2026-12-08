import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import chats from '../src/lib/i18n/ns/chats.js';

// The reduce-motion switch lives in localStorage and Node has none: the stand-in goes in before the import.
const storage = new Map();
globalThis.localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};
const W = await import('../src/lib/stores/pixelwall.js');

test('the palette is the sixteen colours of the spec, in order', () => {
  const spec = readFileSync(new URL('../../../docs/protocol/v2/pixelwall.md', import.meta.url), 'utf8');
  const rows = [...spec.matchAll(/`(#[0-9A-F]{6})`/g)].map((m) => m[1]);
  assert.equal(W.PALETTE.length, 16);
  assert.deepEqual(W.PALETTE, rows.slice(0, 16));
  assert.equal(new Set(W.PALETTE).size, 16);
});

test('the timelapse is the wall after the first k frames, and the same twice', () => {
  const frames = [{ x: 1, y: 1, c: 5 }, { x: 2, y: 1, c: 6 }, { x: 1, y: 1, c: 7 }, { x: 99, y: 0, c: 1 }];
  const a = W.gridAt(4, 4, frames, 3);
  assert.equal(a[1 * 4 + 1], 7, 'the last writer of a cell');
  assert.equal(a[1 * 4 + 2], 6);
  assert.equal(a[0], W.EMPTY);
  assert.deepEqual(W.gridAt(4, 4, frames, 3), a);
  assert.equal(W.gridAt(4, 4, frames, 1)[1 * 4 + 1], 5, 'scrubbing back shows the older pixel');
  assert.equal(W.gridAt(4, 4, frames, 0).every((v) => v === W.EMPTY), true);
  assert.equal(W.gridAt(4, 4, frames, 4).filter((v) => v !== W.EMPTY).length, 2, 'a frame outside the grid is not drawn');
});

test('the playback never redraws more than three times a second and ends', () => {
  assert.equal(W.PLAY_MAX_REDRAWS_PER_SEC, 3);
  assert.ok(1000 / W.PLAY_TICK_MS <= 3);
  for (const total of [1, 10, 500, 100000]) {
    let k = 0;
    let ticks = 0;
    while (k < total && ticks < 10000) { k = W.nextFrame(k, total); ticks++; }
    assert.equal(k, total);
    assert.ok((ticks * W.PLAY_TICK_MS) / 1000 <= W.PLAY_TARGET_SECONDS + 1, `${total} frames take ${ticks} ticks`);
  }
});

test('the wait is counted in whole seconds and shown as m:ss', () => {
  assert.equal(W.waitLeft(0, 1000), 0);
  assert.equal(W.waitLeft(1000, 1000), 0);
  assert.equal(W.waitLeft(61_001, 1000), 61);
  assert.equal(W.clock(61), '1:01');
  assert.equal(W.clock(0), '0:00');
});

test('a point of the canvas is a cell, outside is none', () => {
  const rect = { left: 10, top: 20, width: 160, height: 160 };
  assert.deepEqual(W.cellFromPoint(10, 20, rect, 16, 16), { x: 0, y: 0 });
  assert.deepEqual(W.cellFromPoint(169, 179, rect, 16, 16), { x: 15, y: 15 });
  assert.equal(W.cellFromPoint(170, 100, rect, 16, 16), null);
  assert.equal(W.cellFromPoint(5, 100, rect, 16, 16), null);
  assert.equal(W.cellSize(128, 128, 512), 4);
  assert.equal(W.cellSize(256, 256, 100), 1);
});

test('the settings are checked as the node checks them', () => {
  assert.deepEqual(W.settingsOf({ side: 128, minutes: 5, enabled: true }), { enabled: true, width: 128, height: 128, intervalSecs: 300 });
  assert.equal(W.settingsOf({ side: 7, minutes: 5, enabled: true }), null);
  assert.equal(W.settingsOf({ side: 257, minutes: 5, enabled: true }), null);
  assert.equal(W.settingsOf({ side: 64, minutes: 0.1, enabled: true }), null);
  assert.equal(W.settingsOf({ side: 64, minutes: 1441, enabled: true }), null);
  assert.equal(W.settingsOf({ side: 'x', minutes: 5, enabled: true }), null);
});

test('reduced motion turns the timelapse autoplay off, the system switch or the user one', () => {
  assert.equal(W.timelapseAutoplay(false, false), true);
  assert.equal(W.timelapseAutoplay(true, false), false);
  assert.equal(W.timelapseAutoplay(false, true), false);
});

test('cells come from base64 or a list', () => {
  assert.deepEqual([...W.cellsOf({ cells: btoa(String.fromCharCode(1, 255, 3)) })], [1, 255, 3]);
  assert.deepEqual([...W.cellsOf({ cells: [4, 5] })], [4, 5]);
  assert.equal(W.cellsOf({}).length, 0);
  assert.equal(W.cellsOf({ cells: '***' }).length, 0);
});

test('unconfirmed pixels come with the wall: a list of cells, and the limit', () => {
  assert.deepEqual([...W.pendingOf({ pending: btoa(String.fromCharCode(1, 0, 1)) })], [1, 0, 1]);
  assert.equal(W.pendingOf({}).length, 0);
  assert.equal(W.PENDING_ALPHA, 0.5);
  assert.deepEqual(W.limitOf({ unconfirmed: 3, maxUnconfirmed: 16 }), { n: 3, max: 16, full: false });
  assert.equal(W.limitOf({ unconfirmed: 16, maxUnconfirmed: 16 }).full, true);
  assert.equal(W.limitOf({}).full, false, 'a node that sends no limit is not held to one');
});

const KEYS = [
  'open', 'title', 'hint', 'off', 'offAdmin', 'pick', 'color', 'cell', 'ready', 'wait', 'readonly', 'closed', 'counted', 'timelapse',
  'play', 'pause', 'frame', 'scrub', 'export', 'saved', 'setup', 'enabled', 'side', 'minutes', 'apply', 'applied', 'badSettings', 'motion', 'loading',
  'pending', 'unconfirmed', 'unconfirmedFull', 'needsModerator', 'clearTitle', 'clearPick', 'clearDo', 'cleared',
];

const holes = (v) => [...new Set([...(typeof v === 'string' ? v : Object.values(v).join(' ')).matchAll(/\{(\w+)\}/g)].map((m) => m[1]))].sort();

test('every key of the wall has English and Russian text, and no other key of the wall exists', () => {
  for (const k of KEYS) {
    for (const lang of ['en', 'ru']) {
      const v = chats[lang][`chats.wall.${k}`];
      assert.ok(v, `chats.wall.${k} is missing in ${lang}`);
      for (const x of typeof v === 'string' ? [v] : Object.values(v)) assert.ok(x.trim().length > 0);
    }
    assert.deepEqual(holes(chats.ru[`chats.wall.${k}`]), holes(chats.en[`chats.wall.${k}`]), k);
  }
  const want = KEYS.map((k) => `chats.wall.${k}`).sort();
  assert.deepEqual(Object.keys(chats.en).filter((k) => k.startsWith('chats.wall.')).sort(), want);
  assert.deepEqual(Object.keys(chats.ru).filter((k) => k.startsWith('chats.wall.')).sort(), want);
});

test('Russian texts about the wall are in a neutral form: no verb of the past with a gender', () => {
  const past = /(?:^|[\s,.(])[а-яё]+(?:ал|ала|ило|ил|ила|ел|ела|ыл|ыла|ул|ула)(?=[\s,.!?)]|$)/i;
  for (const k of KEYS) {
    const v = chats.ru[`chats.wall.${k}`];
    for (const x of typeof v === 'string' ? [v] : Object.values(v)) assert.ok(!past.test(x), `${k}: ${x}`);
  }
});
