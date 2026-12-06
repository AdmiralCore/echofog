import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// E19-PHONE-LAYOUT-1: the window on a screen of 375 px. The rules live in the CSS of the components, so these tests read
// the sources; the screens were walked through with ?mock at 375x812 (reports/PHONE-LAYOUT-1.md).

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
const rule = (css, selector) => {
  const at = css.indexOf(selector + ' {');
  assert.ok(at >= 0, 'no rule ' + selector);
  return css.slice(at, css.indexOf('}', at));
};

test('the list of chats may shrink to the width of a narrow screen', () => {
  const css = src('features/chat/PanelHost.svelte');
  assert.match(rule(css, '.host.off'), /min-width:\s*0/);
  assert.match(rule(css, '.host.off .body'), /min-width:\s*0/);
});

test('on a narrow screen a setting is a column: the text over the control', () => {
  const css = src('views/Settings.svelte');
  const block = css.match(/@media \(max-width: 599px\) \{[\s\S]*?\n  \}/);
  assert.ok(block, 'no block for narrow screens');
  assert.match(block[0], /\.field-row > \.grow \{[^}]*flex:\s*1 1 100%/);
  assert.match(block[0], /\.field-row > :global\(button\)[^{]*\{[^}]*width:\s*100%/);
});

test('the card of my contact fits the screen: the code is at most 60 % of the width, the buttons are rows', () => {
  const css = src('views/Chats.svelte');
  assert.match(rule(css, '.qr'), /width:\s*min\(176px, 60%\)/);
  assert.match(css, /@media \(max-width: 599px\) \{[^}]*\.mine-actions[^}]*flex-direction:\s*column/);
});

test('hints for a computer are not shown on the phone', () => {
  const link = src('components/OpenLink.svelte');
  assert.match(link, /\{#if !onPhone\(\)\}[\s\S]{0,400}links\.filePick/);
  assert.match(link, /\{#if !onPhone\(\)\}<p class="small faint hint">/);
  assert.match(src('features/chat/SpacesRail.svelte'), /\{#if !onPhone\(\)\}<kbd class="small faint">Ctrl\+L<\/kbd>\{\/if\}/);
  assert.match(src('views/Shell.svelte'), /hint: onPhone\(\) \? '' : 'Ctrl\+,'/);
});
