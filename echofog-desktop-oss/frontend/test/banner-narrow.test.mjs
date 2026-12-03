// On a phone's width the strip about the missing connection holds its text, two buttons and a cross:
// the strip wraps, and the text keeps a readable width instead of one word per line.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const shell = readFileSync(new URL('../src/lib/views/Shell.svelte', import.meta.url), 'utf8');

// the body of the first rule that begins a line with the selector
function rule(selector) {
  const lines = shell.replaceAll('\r', '').split('\n');
  const at = lines.findIndex((l) => l.trim().startsWith(selector + ' {'));
  assert.ok(at >= 0, 'no rule for ' + selector);
  const rest = lines.slice(at).join('\n');
  return rest.slice(rest.indexOf('{') + 1, rest.indexOf('}'));
}

test('a strip above the content wraps on a narrow screen', () => {
  assert.match(rule('.banner'), /flex-wrap: wrap/);
});

test('the text of a strip keeps a readable width', () => {
  assert.match(rule('.off-text'), /flex: 1 1 [0-9]{3}px/);
  assert.match(rule('.off-text'), /min-width: 0/);
});
