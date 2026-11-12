import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import chats from '../src/lib/i18n/ns/chats.js';

const component = readFileSync(new URL('../src/lib/features/chat/GroupInvites.svelte', import.meta.url), 'utf8');

// bodyOf cuts one function out of the component: from its head to the closing brace in the
// component's two-space indent.
function bodyOf(src, head) {
  const at = src.indexOf(head);
  assert.ok(at >= 0, `${head} is in the panel`);
  return src.slice(at, src.indexOf('\n  }', at) + 4);
}

// the loop of GROUP-INVITE-LOOP-1: a new invitation is an event of the log, the event wakes the
// panel, the panel asks for an invitation again. Reading the list is now all the panel does on its
// own; the quick link is asked for once, and only when there is none.
test('a change of the members reloads the list and makes no invitation', () => {
  const load = bodyOf(component, 'async function refreshList(');
  assert.doesNotMatch(load, /GetGroupInvite|GroupInviteCreate/, 'the list read makes nothing');

  const debounce = component.match(/const DEBOUNCE_MS = (\d+)/);
  assert.ok(debounce, 'the reaction to the members is debounced');
  assert.ok(Number(debounce[1]) >= 300, `debounce ${debounce && debounce[1]} ms is below 300`);

  const reaction = bodyOf(component, 'function scheduleRefresh(');
  assert.match(reaction, /setTimeout\(/, 'the reaction waits for the debounce');
});

test('the quick link is asked for on purpose, not on every event', () => {
  const ensure = bodyOf(component, 'async function ensureQuick(');
  assert.match(ensure, /App\.GetGroupInvite\(/, 'the first opening without a quick link asks for one');
  assert.match(component, /App\.GetGroupInvite\(/, 'the button asks for one too');
  assert.equal(component.split('App.GetGroupInvite(').length - 1, 1, 'one place asks for the quick link');
  assert.equal(component.split('App.GroupInviteCreate(').length - 1, 1, 'the panel itself makes no quick link');
});

// a set of empty duplicates collapses to one: 50 invitations of the same parameters leave 1, and
// the rest are revoked one by one in the background, the panel is not stopped meanwhile.
test('fifty empty duplicates leave one', () => {
  const text = bodyOf(component, 'function duplicates(items)');
  const duplicates = new Function('return (' + text.replace('function duplicates', 'function') + ')')();
  const list = [];
  for (let i = 0; i < 50; i++) {
    list.push({ n: 'n' + i, label: '', uses: 0, used: 0, role: '', approval: false, state: 'active', mine: true });
  }
  const started = Date.now();
  const gone = duplicates(list);
  assert.ok(Date.now() - started < 1000, 'the panel picks the duplicates in well under a second');
  assert.equal(gone.length, 49, 'all but one go');
  assert.ok(!gone.includes('n0'), 'the newest one stays');
  assert.deepEqual(duplicates(list.slice(0, 1)), [], 'a lone invitation is not a duplicate');
  assert.deepEqual(duplicates([{ ...list[1], used: 1 }, list[2]]), [], 'an invitation somebody joined is not a duplicate');
});

test('the duplicates go in the background, one after another', () => {
  const many = bodyOf(component, 'async function revokeMany(');
  assert.match(many, /App\.GroupInviteRevoke\(/, 'each duplicate is revoked');
  assert.match(many, /for \(const n of ids\)/, 'one at a time: the log takes one event each, and the panel stays alive');
  assert.doesNotMatch(many, /Promise\.all/, 'fifty events at once would freeze the screen');
  assert.equal(many.split('refreshList(').length - 1, 1, 'one read of the list at the end, not one per revocation');
  const clean = bodyOf(component, 'async function cleanDuplicates(');
  assert.match(clean, /revokeMany\(ids, true\)/, 'the duplicates use the same one-by-one path');
});

// "Убрать завершённые" is a view of the list, not a change of the log: the panel keeps the finished
// invitations in memory and hides them; "Показать историю" shows them again.
test('finished invitations are hidden without touching the log', () => {
  assert.match(component, /let showHistory = false/);
  const visible = bodyOf(component, 'function visibleInvites(');
  assert.match(visible, /state === 'active'/);
  const toggle = bodyOf(component, 'function showFinished(');
  assert.doesNotMatch(toggle, /App\.|GroupInviteRevoke|refreshList\(/, 'hiding finished invitations makes no event');
  const items = [
    { n: 'a', state: 'active' }, { n: 'b', state: 'expired' }, { n: 'c', state: 'used' }, { n: 'd', state: 'revoked' },
  ];
  const fn = new Function('return (' + visible.replace('function visibleInvites', 'function') + ')')();
  assert.deepEqual(fn(items, false).map((i) => i.n), ['a'], 'by default only the live ones');
  assert.deepEqual(fn(items, true).map((i) => i.n), ['a', 'b', 'c', 'd'], 'the whole history on request');
  assert.match(component, /chats\.inv\.showHistory/);
  assert.match(component, /chats\.inv\.hideDone/);
});

// "Отозвать все мои": the log takes one event per revocation, so they go one after another in the
// background; a single batch event is not in the format, the question is for the ТЕО.
test('revoke all mine goes in the background, one event at a time', () => {
  const all = bodyOf(component, 'async function revokeAllMine(');
  assert.match(all, /mineActive\(list\)/);
  assert.doesNotMatch(all, /Promise\.all/);
  assert.doesNotMatch(all, /GetGroupInvite|ensureQuick/, 'revoking all does not quietly make a new one');
  assert.match(component, /chats\.inv\.revokeAll/);
});

test('the browser form is the default and the app form is beside it', () => {
  assert.match(component, /fromWebLink/);
  assert.match(component, /webLinkOf\(/);
  assert.match(component, /doCopy\('quickWeb'/);
  assert.match(component, /doCopy\('quickApp'/);
  for (const lang of ['en', 'ru']) {
    for (const key of ['chats.inv.copyWeb', 'chats.inv.copyApp', 'chats.inv.showHistory', 'chats.inv.hideDone', 'chats.inv.revokeAll', 'chats.inv.revokeAllAsk']) {
      assert.ok(chats[lang][key] && chats[lang][key].length > 3, `${lang} ${key}`);
    }
  }
});

test('the group file needs no password', () => {
  assert.doesNotMatch(component, /length < 8/, 'no length rule in the panel');
  assert.match(component, /disabled=\{busy \|\| saving\.pass !== saving\.again\}/);
  assert.match(component, /\{#if saving\.pass\}/, 'no repeat field for an empty password');
  for (const lang of ['en', 'ru']) {
    assert.doesNotMatch(chats[lang]['chats.file.pass'], /8/, `${lang} promises no length`);
    assert.match(chats[lang]['chats.file.hint'], /без пароля|no password|without (a password|one)/i, `${lang} says what an empty password means`);
  }
});

test('the panel speaks both languages about the ceiling and the duplicates', () => {
  for (const lang of ['en', 'ru']) {
    for (const key of ['chats.inv.full', 'chats.inv.quickMake', 'chats.inv.dups', 'chats.inv.dupsDone']) {
      assert.ok(chats[lang][key] && chats[lang][key].length > 3, `${lang} ${key}`);
    }
  }
  // the ceiling is one number for the app and the panel: the text takes it, it does not spell it
  const cap = component.match(/const MAX_ACTIVE = (\d+)/);
  assert.ok(cap, 'the ceiling is one constant of the panel');
  for (const lang of ['en', 'ru']) {
    assert.match(chats[lang]['chats.inv.full'], /\{n\}/, `${lang} text takes the number`);
    assert.doesNotMatch(chats[lang]['chats.inv.full'], /\d+ active invitations|\d+ действующих/, `${lang} text spells no number`);
  }
  assert.equal(component.split('MAX_ACTIVE').length - 1, 3, 'the constant is declared and used twice');
});
