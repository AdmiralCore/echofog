import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { toneUnits } from '../src/lib/toneregistry.js';

// A mention stays marked in a message with a tone: its pieces go through ToneText.
const src = (rel) => readFileSync(new URL('../src/lib/' + rel, import.meta.url), 'utf8');

test('the class of a piece survives the cutting into moving letters', () => {
  const [plain, at] = toneUnits([{ text: 'hi ' }, { text: '@bob', cls: 'at me' }]);
  assert.equal(at.cls, 'at me');
  assert.equal('cls' in plain, false);
});

test('ToneText puts it on the piece, and the bubble hands it over and styles it', () => {
  assert.match(src('components/ToneText.svelte'), /class=\{p\.cls \|\| null\}/);
  const bubble = src('features/chat/MessageBubble.svelte');
  assert.match(bubble, /cls: p\.mention \? \(m\.mentioned \? 'at me' : 'at'\) : undefined/);
  assert.match(bubble, /\.text :global\(\.at\) \{/);
  assert.match(bubble, /\.text :global\(\.at\.me\) \{/);
});
