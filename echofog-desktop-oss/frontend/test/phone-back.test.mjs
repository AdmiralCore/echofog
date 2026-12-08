import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { backLayer, goBack, installBack } from '../src/lib/back.js';

// E19-PHONE-NARROW-1: the system's Back of the phone closes what is open on top, and the app leaves only
// when the page has nothing to close (the chat list).

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('Back closes the newest open layer first, and says when there is nothing to close', () => {
  const closed = [];
  const layer = (name) => {
    const l = backLayer(() => {
      closed.push(name);
      l.set(false);
    });
    return l;
  };
  assert.equal(goBack(), false, 'an empty window');
  const chat = layer('chat');
  const panel = layer('panel');
  chat.set(true);
  panel.set(true);
  chat.set(true); // a repeat does not move it above the panel
  assert.equal(goBack(), true);
  assert.equal(goBack(), true);
  assert.deepEqual(closed, ['panel', 'chat']);
  assert.equal(goBack(), false);
});

test('a layer that was closed or destroyed by other means is not asked', () => {
  let asked = 0;
  const a = backLayer(() => asked++);
  const b = backLayer(() => asked++);
  a.set(true);
  b.set(true);
  a.set(false);
  b.destroy();
  assert.equal(goBack(), false);
  assert.equal(asked, 0);
});

test('a layer that stays open still holds Back', () => {
  const busy = backLayer(() => {});
  busy.set(true);
  assert.equal(goBack(), true);
  assert.equal(goBack(), true);
  busy.destroy();
});

test('the host finds the answer of the page', () => {
  const win = {};
  installBack(win);
  assert.equal(win.__efback(), false);
  const l = backLayer(() => l.set(false));
  l.set(true);
  assert.equal(win.__efback(), true);
  assert.equal(win.__efback(), false);
  assert.match(src('android/boot.js'), /installBack\(window\)/);
});

// [file, what Back closes, the registration]
const LAYERS = [
  ['components/ui/Modal.svelte', 'a window', /backLayer\(close\)[\s\S]*\.set\(on\)/],
  ['components/ui/Popover.svelte', 'a popover and the menu of a message', /backLayer\(close\)[\s\S]*\.set\(true\)/],
  ['components/ui/Menu.svelte', 'a drop-down menu', /backLayer\(\(\) => close\(\)\)[\s\S]*\.set\(open\)/],
  ['components/ui/Dialog.svelte', 'a question', /backLayer\(\(\) => answer\(false\)\)[\s\S]*\.set\(!!\$dialog\)/],
  ['components/OpenLink.svelte', 'the open-link window', /backLayer\(close\)[\s\S]*\.set\(!!\$openLink\)/],
  ['components/ErrorScreen.svelte', 'an error screen', /backLayer\(close\)[\s\S]*\.set\(!!\$errorScreen\)/],
  ['features/look/LookPanel.svelte', 'the look panel', /backLayer\(closeLook\)[\s\S]*\.set\(true\)/],
  ['features/chat/Achievements.svelte', 'achievements', /backLayer\(closeScreen\)[\s\S]*\.set\(true\)/],
  ['views/Shell.svelte', 'settings and the other sections', /backLayer\(\(\) => view\.set\('chats'\)\)[\s\S]*\.set\(\$view !== 'chats'\)/],
  ['views/Chats.svelte', 'an open chat of a narrow window', /backLayer\(\(\) => activeId\.set\(''\)\)[\s\S]*\.set\(narrow && opened\)/],
  ['views/Chats.svelte', 'a form of the list', /\.set\(!!panel\)/],
  ['views/Chats.svelte', 'the scanner', /\.set\(scanning\)/],
  ['views/Conversation.svelte', 'the profile of a person', /\.set\(info && conv\.kind === 'direct'\)/],
  ['views/Conversation.svelte', 'the search in the chat', /backLayer\(closeSearch\)[\s\S]*\.set\(searching\)/],
  ['views/Conversation.svelte', 'the list of threads', /\.set\(threadsOpen && !info && !\$thread\)/],
  ['views/Conversation.svelte', 'a thread', /backLayer\(closeThread\)[\s\S]*\.set\(!!\$thread && !info\)/],
  ['views/Conversation.svelte', 'the column of channels', /\.set\(compact && chansOpen\)/],
  ['views/Conversation.svelte', 'the floating list of members', /backLayer\(toggleMembers\)[\s\S]*\.set\(/],
];

for (const [file, what, shape] of LAYERS) {
  test(`${file} lets Back close ${what}`, () => {
    const s = src(file);
    assert.match(s, /import \{ backLayer \} from '(\.\.\/)+back\.js'/);
    assert.match(s, shape);
  });
}
