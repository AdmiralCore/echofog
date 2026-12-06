import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { chatsFor, mergeDraft, hasShare } from '../src/lib/sharein.js';
import android from '../src/lib/i18n/ns/android.js';
import { NAMES_ANSWERED_BY_HOST } from '../src/lib/platform.js';

// PHONE-SHARE-IN-1: "Share → EchoFog" from another app.
const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

const chats = [
  { id: 'd:1', kind: 'direct', name: 'Anna', can: {} },
  { id: 'g:2', kind: 'group', name: 'Family trip', can: { send: true } },
  { id: 'g:3', kind: 'group', name: 'News', can: { send: false } },
  { id: 'd:4', kind: 'direct', name: 'Boris', closed: true, can: {} },
];

test('the list of "who to send to" can be searched, and holds no chat where the user cannot write', () => {
  assert.deepEqual(chatsFor(chats, '').map((c) => c.id), ['d:1', 'g:2']);
  assert.deepEqual(chatsFor(chats, '  fam ').map((c) => c.id), ['g:2'], 'a part of a name, in any case');
  assert.deepEqual(chatsFor(chats, 'zzz'), []);
});

test('a shared text goes after what is written in the field already, never over it', () => {
  assert.equal(mergeDraft('', 'link'), 'link');
  assert.equal(mergeDraft('hello', 'link'), 'hello\nlink');
  assert.equal(mergeDraft('hello', ''), 'hello');
});

test('a share the host reports is read only when it carries something', () => {
  assert.equal(hasShare(null), false);
  assert.equal(hasShare({ text: '', files: 0 }), false);
  assert.equal(hasShare({ text: 'a', files: 0 }), true);
  assert.equal(hasShare({ text: '', files: 2 }), true);
  assert.equal(hasShare('x'), false, 'junk');
});

test('the window asks the host for the share when it is ready, and once for each news of one', () => {
  const shell = read('views/Shell.svelte');
  assert.match(shell, /<ShareIn \/>/);
  assert.match(shell, /TakeShare\(\)/, 'taken after the unlock: the Shell is there only then');
  assert.match(shell, /on\('share:in'/);
  const bridge = read('android/bridge.js');
  assert.match(bridge, /'TakeShare'[\s\S]*share\.start/);
  assert.match(bridge, /'DropShare'[\s\S]*share\.drop/);
  assert.doesNotMatch(bridge, /share\.start[^\n]*\n[^\n]*share:in/, 'the event does not clear the host\'s copy: the unlocked window takes it');
});

test('the dialog sends files by the host\'s own call, puts text in the field and drops the share when done', () => {
  const dialog = read('components/ShareIn.svelte');
  assert.match(dialog, /sendShared\(/);
  assert.match(dialog, /keepDraft\(/);
  assert.equal((dialog.match(/DropShare\(\)/g) || []).length, 2, 'dropped on cancel and after the send: the host keeps no address after');
  const files = read('stores/files.js');
  assert.match(files, /App\.SendSharedGroupFile\(/);
  assert.match(files, /App\.SendSharedFile\(/);
});

test('the names answered by the host include the two calls for shared files', () => {
  assert.ok(NAMES_ANSWERED_BY_HOST.includes('SendSharedFile'));
  assert.ok(NAMES_ANSWERED_BY_HOST.includes('SendSharedGroupFile'));
});

test('the dialog has its words in both languages', () => {
  for (const lang of ['en', 'ru']) {
    for (const k of ['share.title', 'share.search', 'share.files', 'share.empty', 'share.close']) {
      assert.ok(android[lang]['android.' + k] || android[lang][k], lang + ' ' + k);
    }
  }
});
