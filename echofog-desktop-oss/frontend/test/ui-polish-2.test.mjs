import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { placeAt } from '../src/lib/menupos.js';
import { isNoRightError, mayListBans } from '../src/lib/rights.js';

// UI-POLISH-2: a context menu stays inside the window (one helper for all of them), and the window
// asks for the banned list only where the core says the person may ban.
const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const popover = read('../src/lib/components/ui/Popover.svelte');
const participantMenu = read('../src/lib/components/call/ParticipantMenu.svelte');
const conversation = read('../src/lib/views/Conversation.svelte');
const messageMenu = read('../src/lib/features/chat/MessageMenu.svelte');
const chatInfo = read('../src/lib/features/chat/ChatInfo.svelte');
const api = read('../src/lib/api.js');

const VIEW = { w: 1024, h: 800 };
const inside = (p, s) => p.left >= 0 && p.top >= 0 && p.left + p.width <= VIEW.w && p.top + s.h <= VIEW.h;

test('a menu opened near the bottom edge opens upward and stays inside the window', () => {
  const s = { w: 200, h: 300 };
  const p = placeAt({ x: 300, y: 790 }, s, VIEW);
  assert.ok(p.top + s.h <= 792, `top ${p.top}: the bottom stays in view`);
  assert.equal(p.top, 790 - s.h, 'it opens up from the click point');
});

test('a menu opened near the right edge opens to the left and stays inside the window', () => {
  const s = { w: 200, h: 120 };
  const p = placeAt({ x: 1010, y: 100 }, s, VIEW);
  assert.equal(p.left, 1010 - s.w, 'it opens left from the click point');
  assert.ok(p.left + s.w <= VIEW.w - 8);
});

test('a menu opened in the bottom-right corner is inside the window', () => {
  const s = { w: 220, h: 360 };
  assert.ok(inside(placeAt({ x: 1020, y: 796 }, s, VIEW), s));
});

test('a menu bigger than the window is kept inside its height and scrolls', () => {
  const s = { w: 220, h: 2000 };
  const p = placeAt({ x: 500, y: 400 }, s, VIEW);
  assert.ok(p.top >= 8 && p.top <= VIEW.h - 8);
  assert.ok(p.maxHeight <= VIEW.h);
});

test('a menu opened in the top-left corner keeps its place', () => {
  const p = placeAt({ x: 20, y: 30 }, { w: 200, h: 100 }, VIEW);
  assert.equal(p.left, 20);
  assert.equal(p.top, 30);
});

test('every context menu uses the one placement helper', () => {
  assert.match(popover, /import \{ placeAt \} from '\.\.\/\.\.\/menupos\.js'/, 'the popover uses the helper');
  assert.match(popover, /export let point/, 'the popover can open at a click point');
  assert.match(participantMenu, /placeAt\(/, 'the participant menu uses the helper');
  assert.match(conversation, /point: e\.type === 'contextmenu' \? \{ x: e\.clientX, y: e\.clientY \} : null/, 'a right click passes its point');
  assert.match(messageMenu, /<Popover \{anchor\} \{point\}/, 'the message menu passes the point on');
});

test('the banned list is asked for only where the core says the person may ban', () => {
  assert.equal(mayListBans([]), false);
  assert.equal(mayListBans([{ canBan: false }, { canKick: true }]), false);
  assert.equal(mayListBans([{ canBan: false }, { canBan: true }]), true);
  assert.match(chatInfo, /\$: canListBans = group && mayOpenBans\(conv, members\)/, 'the panel decides by the person\'s own right (UI-POLISH-2b)');
  assert.match(chatInfo, /App\.GroupBans\(id\)/, 'the call is still the one the panel uses');
  assert.match(chatInfo, /if \(!mayOpenBans\(conv, members\)\) return/, 'no call without the right');
});

test('a "no right" answer from the core is not logged as an error', () => {
  assert.equal(isNoRightError(new Error('Для этого действия не хватает прав')), true);
  assert.equal(isNoRightError('Для этого действия не хватает прав'), true);
  assert.equal(isNoRightError(new Error('Такого чата нет')), false);
  assert.match(api, /isNoRightError\(err\)/, 'api.js tells the refusal apart');
  assert.match(api, /log\.debug\(/, 'the refusal goes to debug');
});
