import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { isNoRightError } from '../src/lib/rights.js';

const chats = readFileSync(new URL('../src/lib/stores/chats.js', import.meta.url), 'utf8');

test('a write in a timeout is an expected refusal, not a fault', () => {
  assert.equal(isNoRightError(new Error('Вы в тайм-ауте до 14:05')), true);
});

test('a refused join reloads the list, so the line that says why is shown, and the refusal goes on to the screen', () => {
  const join = chats.slice(chats.indexOf('export async function joinGroup'), chats.indexOf('export async function leaveGroup'));
  assert.match(join, /catch \(e\) \{[\s\S]*await loadChats\(\)[\s\S]*throw e;/);
});
