import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { installDom, fakeClock, mount, unmountAll, all, byClass, flush } from './ui-harness.mjs';
import { moduleOf, Slot } from './hide-stubs.mjs';
import * as rules from '../src/lib/album.js';

// The album's bubble, menu, grid and viewer on a fake DOM.

installDom();
fakeClock();

const { writable, get } = await import('./svelte-store-stub.mjs');

const ID = 'a'.repeat(32);
const fid = (k) => String(k).repeat(32).slice(0, 32);
const CAN = { react: true, reply: true, edit: true, delete: true, pin: false };
const photo = (i, extra = {}) => ({
  id: 'p' + i, mine: true, sender: '', ts: 1000 + i, deleted: false, reactions: [], can: CAN, meta: JSON.stringify({ album: { id: ID, i, n: 3 } }),
  file: { fid: fid(i + 1), name: `p${i}.jpg`, size: 10 + i, mime: '' }, text: `p${i}.jpg`, ...extra,
});

const calls = [];
const messages = writable([]);
const transfers = writable({});
const viewer = writable(null);
const opened = [];
const chat = {
  nameOf: writable(() => ''), quoteOf: writable(() => null), authorName: writable(() => 'я'),
  openMenu: (_e, m) => opened.push(m), startReply() {}, startEdit() {}, showThread() {}, goTo() {}, dropDraftOf() {}, fullTime: () => '', openLink() {},
};
const t = writable((k, p) => (p ? k + ' ' + JSON.stringify(p) : k));
const chats = {
  messages,
  react: async (...a) => { calls.push(['react', ...a]); return true; },
  deleteMessage: async (...a) => { calls.push(['delete', ...a]); return true; },
  pinMessage: async () => true,
  preview: () => '',
  send: async () => true,
};
const stubs = {
  '../../i18n/index.js': { t, lang: writable('ru'), tr: (k) => k, intlLocale: () => 'ru' },
  '../../stores/chats.js': chats,
  '../../stores/session.js': { me: writable({ id: 'me' }) },
  '../../stores/saved.js': { savedIds: writable(new Set()), toggleSaved: async () => null, saveAsFile: async () => {}, jumpTo: writable(null) },
  '../../stores/dialog.js': { ask: async (q) => { calls.push(['ask', q.message]); return true; } },
  '../../stores/files.js': { transfers, accept: (id) => calls.push(['accept', id]), openFile: () => {}, progress: () => 0 },
  '../../stores/album.js': { viewer, closeViewer: () => viewer.set(null), openViewer: (...a) => opened.push(a), pictureOf: async () => '' },
  '../../album.js': rules,
  '../../format.js': { bytes: String, time: () => '' },
  '../../platform.js': { offers: () => false },
  '../../api.js': { copy: async () => true },
  './context.js': { useChat: () => chat, stateOf: () => 'sent', sameGroup: () => false, dayKey: (ts) => String(ts) },
  '../../components/ui/Popover.svelte': { default: Slot },
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});

const settle = async () => { for (let i = 0; i < 20; i++) await Promise.resolve(); flush(); };
const press = async (el) => { for (const f of el.handlers.click || []) f({ stopPropagation() {}, preventDefault() {}, currentTarget: el, target: el }); await settle(); };
const of = (k) => calls.filter((c) => c[0] === k);

afterEach(() => { unmountAll(); calls.length = 0; opened.length = 0; viewer.set(null); transfers.set({}); });

// ---- 1: reactions and the state of every picture show on the album ----------------------------------------------

const liked = () => [
  photo(0, { reactions: [{ emoji: '👍', count: 1, mine: false, by: ['bob'] }] }),
  photo(1, { reactions: [{ emoji: '👍', count: 2, mine: true, by: ['bob', 'me'] }, { emoji: '🔥', count: 1, mine: false, by: ['carol'] }] }),
  photo(2, { pending: true, state: 'queued' }),
];

test('a reaction to any picture of an album shows under the album, each person once', () => {
  const [m] = rules.collapse(liked()).list;
  assert.deepEqual(m.reactions.map((r) => [r.emoji, r.count, r.mine, r.by]), [['👍', 2, true, ['bob', 'me']], ['🔥', 1, false, ['carol']]]);
  assert.ok(m.pending, 'one picture still on its way');
  assert.equal(m.state, 'queued');
  const failed = rules.collapse([photo(0), photo(1, { failed: true, state: 'expired' }), photo(2, { pending: true, state: 'queued' })]).list[0];
  assert.ok(failed.failed, 'one picture did not go');
});

test('taking a reaction back under the album takes it from the pictures that carry it', async () => {
  const [m] = rules.collapse(liked()).list;
  assert.deepEqual(rules.reactionTargets(m, '👍', false), ['p1']);
  assert.deepEqual(rules.reactionTargets(m, '😂', true), ['p0'], 'a new one goes on the first');
  const { default: Menu } = await import('../src/lib/features/chat/MessageMenu.svelte');
  const { target } = mount(Menu, { conv: { id: 'c', kind: 'group' }, m, anchor: null });
  await press(all(target, (e) => e.attrs.title === '👍')[0]);
  assert.deepEqual(of('react'), [['react', 'p1', '👍', false]]);
  const { default: Bubble } = await import('../src/lib/features/chat/MessageBubble.svelte');
  calls.length = 0;
  const bubble = mount(Bubble, { m, conv: { id: 'c', kind: 'group' } });
  await press(byClass(bubble.target, 'rx')[0]);
  assert.deepEqual(of('react'), [['react', 'p1', '👍', false]]);
});

// ---- 2: delete on the album is delete of the album ------------------------------------------------------------

const menuOf = async (m) => {
  const { default: Menu } = await import('../src/lib/features/chat/MessageMenu.svelte');
  return mount(Menu, { conv: { id: 'c', kind: 'group' }, m, anchor: null });
};

test('delete on the bubble of an album removes every picture of it, and says so before', async () => {
  const gone = photo(1, { deleted: true, file: null });
  const stranger = photo(2, { id: 'other', mine: false, sender: 'bob' }); // the same id written by somebody else
  messages.set([photo(0), gone, photo(2), stranger]);
  const [m] = rules.collapse(get(messages)).list;
  const { target } = await menuOf(m);
  await press(byClass(target, 'danger-item')[0]);
  assert.deepEqual(of('ask'), [['ask', 'chats.confirm.deleteAlbum {"n":2}']]);
  assert.deepEqual(of('delete'), [['delete', 'p2'], ['delete', 'p0']], 'the one with the caption goes last');
});

test('delete on the menu of one picture removes that picture', async () => {
  messages.set([photo(0), photo(1), photo(2)]);
  const { target } = await menuOf(photo(1));
  await press(byClass(target, 'danger-item')[0]);
  assert.deepEqual(of('ask'), [['ask', 'chats.confirm.deleteMsg']]);
  assert.deepEqual(of('delete'), [['delete', 'p1']]);
});

test('a deleted picture in the middle does not cut the album in two and is not in its grid', () => {
  const gone = photo(1, { deleted: true });
  const { list, shownAs } = rules.collapse([photo(0), gone, photo(2)]);
  assert.deepEqual(list.map((m) => m.id), ['p0', 'p1']);
  assert.deepEqual(list[0].album.items.map((x) => x.fid), [fid(1), fid(3)]);
  assert.ok(list[1].deleted && !list[1].album);
  assert.equal(shownAs.p2, 'p0');
});

// ---- 3: the caption of an album, edited ---------------------------------------------------------------------

const direct = (extra = {}) => ({
  id: 'd', mine: true, deleted: false, reactions: [], can: CAN, file: null, text: 'Альбом: 2',
  meta: JSON.stringify({ album: { fids: [fid(1), fid(2)], nocap: true } }), ...extra,
});

test('a caption an edit gave to an album of a direct chat is shown', () => {
  assert.equal(rules.collapse([direct()]).list[0].text, '');
  assert.equal(rules.collapse([direct({ edited: true, text: 'новая подпись' })]).list[0].text, 'новая подпись');
});

test('the arrow up opens the caption of an album, not the text under it', () => {
  const d = rules.lastEditable([photo(0), direct()]);
  assert.deepEqual([d.id, d.text], ['d', '']);
  const g = rules.lastEditable([photo(0, { text: 'с прогулки' }), photo(1), photo(2)]);
  assert.deepEqual([g.id, g.text], ['p0', 'с прогулки'], 'the message that carries the caption');
  assert.equal(rules.lastEditable([{ id: 'x', can: {} }]), null);
  const view = readFileSync(new URL('../src/lib/views/Conversation.svelte', import.meta.url), 'utf8');
  assert.ok(view.includes('lastEditable($messages)'));
});

test('the menu of a picture other than the first offers no edit: its text is shown nowhere', async () => {
  const [m] = rules.collapse([photo(0), photo(1), photo(2)]).list;
  const { default: Grid } = await import('../src/lib/features/chat/AlbumGrid.svelte');
  const { target } = mount(Grid, { m, conv: { id: 'c', kind: 'group' } });
  const tiles = byClass(target, 'tile');
  for (const tile of tiles) for (const f of tile.handlers.contextmenu) f({ stopPropagation() {}, preventDefault() {} });
  assert.deepEqual(opened.map((x) => [x.id, x.can.edit, x.can.delete]), [['p0', true, true], ['p1', false, true], ['p2', false, true]]);
});

// ---- the grid's own files, the viewer, jumps ------------------------------------------------------------------

test('the grid of a direct chat takes only offers of this chat and of the side of the message', () => {
  const conv = { peerId: 'bobnode' };
  const m = { mine: false, album: { direct: true } };
  const item = { fid: fid(1) };
  const x = { id: fid(1), dir: 'in', peer: 'bobnode', state: 'offered' };
  assert.equal(rules.tileTransfer({ [x.id]: x }, item, m, conv), x);
  for (const [name, other] of Object.entries({ peer: { peer: 'carolnode' }, side: { dir: 'out' }, group: { group: 'g' } })) {
    assert.equal(rules.tileTransfer({ [x.id]: { ...x, ...other } }, item, m, conv), null, name);
  }
  const posted = { ...x, group: 'g', peer: '' };
  assert.equal(rules.tileTransfer({ [x.id]: posted }, item, { mine: false, album: { direct: false } }, conv), posted);
});

test('a file is on this computer once it is here: mine with its path, theirs when fetched and not cleared', () => {
  assert.ok(rules.onDevice({ dir: 'out', path: 'C:/a.jpg' }));
  assert.ok(!rules.onDevice({ dir: 'out', path: '' }), 'posted from another device');
  assert.ok(rules.onDevice({ dir: 'in', state: 'done' }));
  assert.ok(!rules.onDevice({ dir: 'in', state: 'done', cleared: true }));
  assert.ok(!rules.onDevice({ dir: 'in', state: 'offered' }));
  assert.ok(!rules.onDevice(null));
});

test('opening a picture fetches it, and paging fetches the next', async () => {
  const keys = [];
  window.addEventListener = (ev, fn) => { if (ev === 'keydown') keys.push(fn); };
  const [m] = rules.collapse([photo(0, { mine: false }), photo(1, { mine: false }), photo(2, { mine: false })]).list;
  transfers.set(Object.fromEntries([1, 2, 3].map((k) => [fid(k), { id: fid(k), dir: 'in', group: 'g', state: 'offered', name: 'p.jpg', size: 1 }])));
  const { default: Viewer } = await import('../src/lib/features/chat/AlbumViewer.svelte');
  const { target } = mount(Viewer);
  assert.equal(of('accept').length, 0);
  viewer.set({ conv: { id: 'c', kind: 'group' }, m, index: 0 });
  await settle();
  assert.deepEqual(of('accept'), [['accept', fid(1)]]);
  const nav = (label) => all(target, (e) => e.attrs['aria-label'] === label)[0];
  await press(nav('chats.album.next'));
  assert.equal(get(viewer).index, 1);
  assert.deepEqual(of('accept').map((c) => c[1]), [fid(1), fid(2)]);
  const key = async (k) => { for (const f of keys) f({ key: k, preventDefault() {}, stopPropagation() {} }); await settle(); };
  await key('ArrowRight');
  assert.equal(get(viewer).index, 2);
  await key('ArrowRight');
  assert.equal(get(viewer).index, 2, 'the end');
  await key('ArrowLeft');
  assert.equal(get(viewer).index, 1);
  await press(nav('chats.album.prev'));
  assert.equal(get(viewer).index, 0);
  await key('Escape');
  assert.equal(get(viewer), null);
});

test('a jump to a picture hidden in a grid lands on the grid', async () => {
  globalThis.CSS = { escape: (s) => s };
  globalThis.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  messages.set([photo(0), photo(1), photo(2)]);
  const { default: List } = await import('../src/lib/features/chat/MessageList.svelte');
  const { target, component } = mount(List, { conv: { id: 'c', kind: 'group', unread: 0 } });
  const asked = [];
  for (const el of all(target, () => true)) el.querySelector = (sel) => { asked.push(sel); return null; };
  await component.reveal('p2', false);
  assert.deepEqual(asked, ['[data-mid="p0"]']);
});
