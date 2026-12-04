import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { watchWidth } from '../src/lib/autogrow.js';

// E19-PHONE-NARROW-1: what the run on a 360 px phone showed.

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

// the message box was measured while the chat was still being laid out and stayed as tall as six lines
test('the message box is measured again when its width changes, and only then', () => {
  let notify;
  let stopped = false;
  class Observer {
    constructor(cb) { notify = cb; }
    observe(node) { assert.equal(node, box); }
    disconnect() { stopped = true; }
  }
  const box = { clientWidth: 0 };
  let measured = 0;
  const stop = watchWidth(box, () => measured++, Observer);
  notify();
  box.clientWidth = 216;
  notify();
  notify(); // the height it set itself is not a new width
  assert.equal(measured, 2);
  stop();
  assert.equal(stopped, true);
});

test('a window without the observer keeps working', () => {
  assert.doesNotThrow(() => watchWidth({}, () => {}, null)());
});

test('the composer watches the width of its box', () => {
  assert.match(src('features/chat/Composer.svelte'), /onMount\(\(\) => watchWidth\(input, grow\)\)/);
});

test('a form of the list that does not fit scrolls, and the search keeps its height', () => {
  const s = src('views/Chats.svelte');
  assert.match(s, /\n\s*\.sheet \{[^}]*overflow: hidden auto;[^}]*min-height: 0;/);
  assert.match(s, /\n\s*\.search \{\s*flex: none;/);
});

// the profile slides in from 40 px to the right; unclipped it made the phone's window 400 px wide
test('a narrow window clips what slides in from the side', () => {
  assert.match(src('views/Chats.svelte'), /\.chats\.narrow \{ overflow: hidden; \}/);
});
