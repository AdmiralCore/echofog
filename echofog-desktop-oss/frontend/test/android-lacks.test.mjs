import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// E19-5: what the Android app cannot do yet is not offered there, so nobody runs into "not available on Android
// yet" by pressing a button. Every entry point asks lib/platform.js.

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the phone offers nothing of what it lacks, the desktop offers all', async () => {
  const { offers, NOT_ON_PHONE } = await import('../src/lib/platform.js');
  delete globalThis.window;
  for (const what of NOT_ON_PHONE) assert.equal(offers(what), true, what);
  globalThis.window = {};
  for (const what of NOT_ON_PHONE) assert.equal(offers(what), true, what);
  globalThis.window = { __efandroid: {} };
  for (const what of NOT_ON_PHONE) assert.equal(offers(what), false, what);
  assert.equal(offers('text'), true);
  delete globalThis.window;
});

// [component, what it asks about, a line of markup or of code that stands behind the question]
const GATES = [
  ['features/chat/ChatHeader.svelte', 'groupCall', /\{#if calls && \(conv\.kind === 'direct' \|\| offers\('groupCall'\)\)\}/],
  ['features/chat/ChatHeader.svelte', 'videoCall', /\{#if offers\('videoCall'\)\}\s*<button class="icon" title=\{\$t\('chats\.videoCall'\)\}/],
  ['features/chat/ContactProfile.svelte', 'videoCall', /\{#if offers\('videoCall'\)\}\s*<button class="q" title=\{\$t\('chats\.videoCall'\)\}/],
  ['views/Conversation.svelte', 'groupCall', /\{#if groupCall && !inThisCall && offers\('groupCall'\)\}/],
  ['features/chat/ContactProfile.svelte', 'notify', /\{#if offers\('notify'\)\}\s*<NotifyChoice/],
  ['features/chat/ChannelRow.svelte', 'groupCall', /\{#if !ch\.voice \|\| offers\('groupCall'\)\}/],
  ['features/chat/Composer.svelte', 'files', /\{#if offers\('files'\)\}\s*\{#if files && !editing\}\s*<button type="button" class="attach" title=\{\$t\('files\.attach'\)\}/],
  ['features/chat/MessageMenu.svelte', 'saved', /!inThread && offers\('saved'\)\}<button class="item" on:click=\{save\}/],
  ['features/chat/MessageMenu.svelte', 'saved', /m\.text && offers\('saved'\)\}<button class="item" on:click=\{saveFile\}/],
  ['views/Chats.svelte', 'saved', /savedRow = offers\('saved'\) &&/],
  ['features/chat/ChatInfo.svelte', 'notify', /\{#if offers\('notify'\)\}\s*<NotifyChoice/],
  ['features/chat/ChatInfo.svelte', 'wall', /group && offers\('wall'\)\}<button/],
  ['features/chat/ChatInfo.svelte', 'phoneGame', /offers\('phoneGame'\)\}<button/],
  ['features/chat/ChatInfo.svelte', 'sounds', /conv\.can\.manage && offers\('sounds'\)\}<SoundPack/],
  ['features/chat/ChatInfo.svelte', 'deleteSpace', /\{#if offers\('deleteSpace'\)\}\s*<button class="danger with-icon wide" on:click=\{\(\) => \(deleting/],
  ['features/chat/GroupInvites.svelte', 'inviteFile', /\{#if offers\('inviteFile'\)\}\s*<button class="link-btn small" on:click=\{\(\) => \{ saving/],
  ['features/chat/Achievements.svelte', 'saveCard', /offers\('saveCard'\)\}<button class="small" on:click=\{\(\) => saveCard/],
  ['features/chat/Wrapped.svelte', 'saveCard', /offers\('saveCard'\)\}<button class="ghost small" on:click=\{\(\) => saveCard/],
  ['stores/lan.js', 'lan', /export function startLan\(\) \{\s*if \(!offers\('lan'\)\) return \(\) => \{\};/],
  ['views/Settings.svelte', 'lan', /\{ id: 'lan', g: 'network', lacks: 'lan'/],
  ['views/Settings.svelte', 'protocol', /\{ id: 'protocol', g: 'network', lacks: 'protocol'/],
  ['views/Settings.svelte', 'anon', /\{ id: 'anon', g: 'network', lacks: 'anon'/],
  ['views/Settings.svelte', 'proxy', /\{ id: 'proxy', g: 'network', lacks: 'proxy'/],
  ['views/Settings.svelte', 'a section that is lacking', /\$: shown = \(id\) => there\(id\) &&/],
  ['views/Chats.svelte', 'protocol', /<p class="small faint" hidden=\{!offers\('protocol'\)\}>\{\$t\('chats\.emptyMoved'\)\}/],
];

for (const [file, what, shape] of GATES) {
  test(`${file} asks before it offers: ${what}`, () => {
    const s = src(file);
    assert.match(s, /import \{ offers \} from '\.\.\/(\.\.\/)?platform\.js'|import \{ offers \} from '\.\.\/platform\.js'/);
    assert.match(s, shape);
  });
}

// E19-CALL-RING-UI-1: a voice call of two works on the phone; video, calls of groups and voice rooms do not yet.
test('the phone offers a voice call of two', async () => {
  const { offers, NOT_ON_PHONE } = await import('../src/lib/platform.js');
  assert.deepEqual(NOT_ON_PHONE.filter((n) => /call/i.test(n)), ['videoCall', 'groupCall']);
  globalThis.window = { __efandroid: {} };
  assert.equal(offers('calls'), true);
  delete globalThis.window;
  assert.doesNotMatch(src('features/chat/ContactProfile.svelte'), /offers\('calls'\)/);
  assert.doesNotMatch(src('features/chat/ChatHeader.svelte'), /offers\('calls'\)/);
});

// A drawing is an ordinary message and works on the phone: no question stands before its button.
test('the phone keeps the drawing button', () => {
  assert.match(src('features/chat/Composer.svelte'), /<div class="field"[^>]*>\s*\{#if !editing\}\s*<button type="button" class="attach" title=\{\$t\('chats\.doodle'\)\}/);
});
