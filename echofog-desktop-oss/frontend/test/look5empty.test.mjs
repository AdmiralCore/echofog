import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const src = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');

// The screen "Choose a chat" is the section of the list view with the opaque page colour; over an own background of the
// whole window it must be see-through like the other panels, and without one it must keep its colour.
test('the empty screen of the chats lets the background of the window through, and only under an own background', () => {
  const chats = src('lib/views/Chats.svelte');
  assert.match(chats, /section \{[^}]*background: var\(--bg\)/, 'the section is opaque by itself');
  const css = src('lookbg.css').replace(/\/\*[\s\S]*?\*\//g, '');
  const rule = [...css.matchAll(/([^{}]+)\{([^}]*)\}/g)].find((m) => /\.chats\s*>\s*section/.test(m[1]));
  assert.ok(rule, 'a rule for the section');
  assert.match(rule[1], /html\[data-userbg\]/);
  assert.match(rule[2], /background:\s*color-mix\(in srgb, var\(--bg\) calc\(var\(--pane-op\) \* 0\.45%\), transparent\)/);
  assert.match(chats, /class="chats/);
});
