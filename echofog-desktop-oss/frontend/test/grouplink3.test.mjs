import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { classifyLink, fromWebLink, webLinkOf, findGroupLink, linkCard, linkProblem, looksLikeLink, onlyGroupLink, MAX_GROUP_LINK } from '../src/lib/links.js';

// UI-GROUPLINK-3: a space invitation of a maker without a listener is echofog-group:3:… (the core's
// internal/v2/app/grouplink.go). The window takes it like :2 and never rewrites it into :2.

const data = (pad) => Buffer.from(JSON.stringify({ g: 'ab'.repeat(32), c: { card: 'A'.repeat(pad) } })).toString('base64url');
const D = data(1400);
const V3 = `echofog-group:3:${D}`;
const V2 = `echofog-group:2:${D}`;

const wrap = (s, n) => s.match(new RegExp(`.{1,${n}}`, 'g')).join('\r\n');
const page = (frag) => `https://admiralcore.github.io/echofog/join/#${frag}`;

test('a :3 invitation is a group link in every way it is pasted, and stays :3', () => {
  for (const s of [V3, `  ${V3}\n`, `Заходите: ${V3}.`, wrap(V3, 76), page(V3), page(encodeURIComponent(V3))]) {
    const c = classifyLink(s);
    assert.equal(c?.kind, 'group', s.slice(0, 60));
    assert.equal(c.text, V3);
    assert.equal(fromWebLink(s), V3);
  }
});

test('the dialog draws the group card for it, and a message holds it', () => {
  assert.equal(linkCard(classifyLink(V3), null, true), 'group');
  assert.equal(findGroupLink(V3), V3);
  assert.equal(findGroupLink(`вот приглашение ${V3} заходите`), V3);
  assert.equal(findGroupLink(page(V3)), V3);
});

test(':2 is read as before', () => {
  assert.equal(classifyLink(V2)?.text, V2);
  assert.equal(findGroupLink(V2), V2);
  assert.equal(webLinkOf(V2), page(`group/${D}`));
});

// INVITE-WEB-V3-1: the https form of a :3 invitation is the core's …/join/#group/v3_<data>
// (internal/v2/app/groupbook.go, webInvite).
test('a :3 invitation goes to the https form and comes back as :3', () => {
  const web = page(`group/v3_${D}`);
  assert.equal(webLinkOf(V3), web);
  assert.equal(webLinkOf(web), web);
  for (const s of [web, `Заходите: ${web}.`, wrap(web, 76), page(`g/v3_${D}`), `echofog://group/v3_${D}`]) {
    assert.equal(fromWebLink(s), V3, s.slice(0, 60));
    assert.equal(classifyLink(s)?.text, V3);
  }
  assert.equal(findGroupLink(`вот ${web} заходите`), V3);
  // the form without the mark stays a :2 one
  assert.equal(fromWebLink(page(`group/${D}`)), V2);
});

test('damaged, too long and unknown ones are not links', () => {
  const cut = V3.slice(0, 200);
  assert.equal(classifyLink(cut), null);
  assert.equal(linkProblem(cut), 'damaged');
  assert.ok(looksLikeLink(cut), 'pasting it still opens the dialog');
  assert.equal(classifyLink('echofog-group:3:!!!'), null);
  assert.equal(classifyLink('echofog-group:3:'), null);
  assert.equal(classifyLink(`echofog-group:4:${D}`), null);
  assert.equal(findGroupLink(`echofog-group:4:${D}`), '');
  const long = `echofog-group:3:${data(MAX_GROUP_LINK)}`;
  assert.equal(classifyLink(long), null);
  assert.equal(linkProblem(long), 'long');
});

test('a message that is only an invitation is told apart from one with words', () => {
  assert.ok(onlyGroupLink(V3));
  assert.ok(onlyGroupLink(`  ${V2}\n`));
  assert.ok(!onlyGroupLink(`вот приглашение ${V3}`));
  assert.ok(!onlyGroupLink('hello'));
});

const src = (rel) => readFileSync(new URL('../src/lib/' + rel, import.meta.url), 'utf8');

test('in a chat the card stands in place of a bare invitation, once the card has read it', () => {
  assert.match(src('features/chat/InviteCard.svelte'), /export let shown = false;/);
  assert.match(src('features/chat/InviteCard.svelte'), /\$: shown = !!info;/);
  const bubble = src('features/chat/MessageBubble.svelte');
  assert.match(bubble, /\$: cardOnly = \(!!groupLink \|\| otherCards\.length > 0\) && \(!groupLink \|\| cardShown\) && onlyLinks\(m\.text\);/);
  assert.match(bubble, /\{#if !cardOnly\}\s*<span class="text[ "]/);
  assert.match(bubble, /<InviteCard link=\{groupLink\} mine=\{m\.mine\} bind:shown=\{cardShown\} \/>/);
});

test('without an https form there is no https copy button', () => {
  const panel = src('features/chat/GroupInvites.svelte');
  assert.doesNotMatch(panel, /doCopy\('quickWeb', quickWeb \|\| /, 'the raw link is never handed out as https');
  assert.equal((panel.match(/\{#if quickWeb\}/g) || []).length, 2, 'both https buttons of the quick link');
  assert.match(panel, /\{#if webLinkOfInvite\(inv\)\}\s*<button[^>]*chats\.inv\.copyWeb/, 'and the one of a row');
});

test('"+ → Join" shows the same preview as "Open a link"', () => {
  const view = src('views/Chats.svelte');
  assert.match(view, /on:submit\|preventDefault=\{submitJoin\}/);
  const body = view.slice(view.indexOf('function submitJoin('));
  const fn = body.slice(0, body.indexOf('\n  }') + 4);
  assert.match(fn, /classifyLink\(invite\)/);
  assert.match(fn, /openLinkDialog\(link\.text\)/);
});
