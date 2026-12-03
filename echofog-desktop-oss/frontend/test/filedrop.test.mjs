import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { installDropGuard, dropRoute, handleFileDrop } from '../src/lib/filedrop.js';

const src = (p) => readFileSync(new URL('../' + p, import.meta.url), 'utf8');

/** An element that answers closest() for the attributes it (or an ancestor) carries. */
function el({ chat, here, editable } = {}) {
  const node = {
    getAttribute: (n) => (n === 'data-drop-chat' ? chat ?? null : null),
    hasAttribute: (n) => (n === 'data-drop-chat' ? chat !== undefined : n === 'data-drop-here' ? !!here : false),
    closest: (sel) => {
      if (/input|textarea|contenteditable/.test(sel)) return editable ? node : null;
      if (chat !== undefined && sel.includes('data-drop-chat')) return node;
      if (here && sel.includes('data-drop-here')) return node;
      return null;
    },
  };
  return node;
}

function fakeWindow() {
  const handlers = {};
  return {
    addEventListener: (t, f) => { handlers[t] = f; },
    removeEventListener: (t) => { delete handlers[t]; },
    fire(type, target, types, extra = {}) {
      const e = {
        target, defaultPrevented: false, dataTransfer: { types, dropEffect: 'unset' },
        preventDefault() { this.defaultPrevented = true; }, ...extra,
      };
      handlers[type]?.(e);
      return e;
    },
  };
}

// path (b): an image or link of a bubble dragged elsewhere in the window; path (a): a file from Explorer
const bubble = ['text/plain', 'text/uri-list', 'text/html', 'Files'];
const link = ['text/uri-list', 'text/plain'];
const explorer = ['Files'];

test('no drop outside a zone navigates the web view', () => {
  const win = fakeWindow();
  installDropGuard(win);
  for (const types of [bubble, link, explorer]) {
    assert.equal(win.fire('dragover', el(), types).defaultPrevented, true, 'dragover ' + types);
    assert.equal(win.fire('drop', el(), types).defaultPrevented, true, 'drop ' + types);
  }
});

test('outside a zone the pointer says no; files over a zone say copy', () => {
  const win = fakeWindow();
  installDropGuard(win);
  assert.equal(win.fire('dragover', el(), explorer).dataTransfer.dropEffect, 'none');
  assert.equal(win.fire('dragover', el(), link).dataTransfer.dropEffect, 'none');
  assert.equal(win.fire('dragover', el({ here: true }), explorer).dataTransfer.dropEffect, 'copy');
});

test('a zone of its own (reordering) keeps its effect', () => {
  const win = fakeWindow();
  installDropGuard(win);
  const e = win.fire('dragover', el(), ['text/plain'], { defaultPrevented: true });
  assert.equal(e.dataTransfer.dropEffect, 'unset');
});

test('text dragged into a field is still inserted, a file is not opened there', () => {
  const win = fakeWindow();
  installDropGuard(win);
  assert.equal(win.fire('drop', el({ editable: true }), ['text/plain']).defaultPrevented, false);
  assert.equal(win.fire('drop', el({ editable: true }), explorer).defaultPrevented, true);
});

test('dropRoute: the open chat, a row or space, elsewhere', () => {
  assert.deepEqual(dropRoute(el({ here: true })), { kind: 'here' });
  assert.deepEqual(dropRoute(el({ chat: 'g:1' })), { kind: 'chat', id: 'g:1' });
  assert.equal(dropRoute(el()), null);
  assert.equal(dropRoute(null), null);
});

function world({ active = 'd:a', target } = {}) {
  const log = [];
  let activeId = active;
  const chats = [
    { id: 'd:a', can: { files: true } },
    { id: 'g:1', can: { files: true } },
    { id: 'g:ro', can: { files: false } },
  ];
  return {
    log,
    deps: {
      elementAt: () => target,
      activeId: () => activeId,
      chats: () => chats,
      channel: () => (activeId === 'g:1' ? 'ch1' : ''),
      openChat: async (id) => { log.push(['open', id]); activeId = id; },
      showChats: () => log.push(['view']),
      send: async (conv, paths, ch) => log.push(['send', conv.id, paths, ch]),
    },
  };
}

test('files on the open chat are sent there, in the channel shown', async () => {
  const w = world({ active: 'g:1', target: el({ here: true }) });
  await handleFileDrop(1, 2, ['C:/a.txt'], w.deps);
  assert.deepEqual(w.log, [['send', 'g:1', ['C:/a.txt'], 'ch1']]);
});

test('files on another chat row or space open it first, then offer them', async () => {
  const w = world({ target: el({ chat: 'g:1' }) });
  await handleFileDrop(1, 2, ['C:/a.txt'], w.deps);
  assert.deepEqual(w.log, [['view'], ['open', 'g:1'], ['send', 'g:1', ['C:/a.txt'], 'ch1']]);
});

test('files on the row of the chat already open do not reopen it', async () => {
  const w = world({ target: el({ chat: 'd:a' }) });
  await handleFileDrop(1, 2, ['C:/a.txt'], w.deps);
  assert.deepEqual(w.log, [['view'], ['send', 'd:a', ['C:/a.txt'], '']]);
});

test('elsewhere, no paths, or a chat that takes no files: nothing', async () => {
  for (const [target, paths] of [[el(), ['C:/a']], [el({ here: true }), []], [el({ chat: 'g:ro' }), ['C:/a']], [el({ chat: 'gone' }), ['C:/a']]]) {
    const w = world({ target });
    await handleFileDrop(1, 2, paths, w.deps);
    assert.deepEqual(w.log, []);
  }
});

test('the window is wired: guard at start, one drop listener, zones marked, the web view may receive drops', () => {
  assert.match(src('src/main.js'), /installDropGuard\(\)/);
  const shell = src('src/lib/views/Shell.svelte');
  assert.match(shell, /OnFileDrop\?\.\(/);
  assert.match(shell, /OnFileDropOff/);
  assert.doesNotMatch(src('src/lib/views/Conversation.svelte'), /OnFileDrop/);
  assert.match(src('src/lib/views/Conversation.svelte'), /class="main" data-drop-here/);
  assert.match(src('src/lib/views/Chats.svelte'), /data-drop-chat=\{c\.id\}/);
  assert.match(src('src/lib/features/chat/SpacesRail.svelte'), /data-drop-chat=\{c\.id\}/);
  assert.match(src('src/app.css'), /\[data-drop-chat\][^{]*\{[^}]*--wails-drop-target: drop/);
  // with the web view's own drop switched off the page gets no drag events at all and Wails reports no file
  assert.doesNotMatch(src('../main.go'), /DisableWebViewDrop: true/);
});

// there is no forwarding in protocol 2: a picture or a link of a bubble is not dragged at all, so it cannot arrive in
// another chat as a "file"
test('pictures and links are not dragged; a draggable row with a picture in it still is', () => {
  const win = fakeWindow();
  installDropGuard(win);
  const start = (tag, own) => {
    const node = { closest: (sel) => (sel === '[draggable="true"]' ? (own ? node : null) : sel === 'img, a[href]' && tag ? node : null) };
    return win.fire('dragstart', node, []).defaultPrevented;
  };
  assert.equal(start('img', false), true);
  assert.equal(start('img', true), false);
  assert.equal(start('', false), false);
});
