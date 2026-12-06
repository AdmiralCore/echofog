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
  assert.match(link, /\{:else if !onPhone\(\)\}[\s\S]{0,200}links\.filePick/);
  assert.match(link, /\{#if !onPhone\(\)\}<p class="small faint hint">/);
  assert.match(src('features/chat/SpacesRail.svelte'), /\{#if !onPhone\(\)\}<kbd class="small faint">Ctrl\+L<\/kbd>\{\/if\}/);
  assert.match(src('views/Shell.svelte'), /hint: onPhone\(\) \? '' : 'Ctrl\+,'/);
});

test('a segmented control fits the card on a narrow screen, and the head of a card lets the control drop under the text', () => {
  const tabs = src('components/ui/Tabs.svelte');
  const block = tabs.match(/@media \(max-width: 599px\) \{[\s\S]*?\n    \}/);
  assert.ok(block, 'no block for narrow screens in Tabs');
  assert.match(block[0], /\.segment \{[^}]*max-width:\s*100%/);
  assert.match(block[0], /\.segment button \{[^}]*flex:\s*1 1 auto[^}]*min-width:\s*0/);
  const css = readFileSync(new URL('../src/app.css', import.meta.url), 'utf8');
  const head = css.match(/@media \(max-width: 599px\) \{\s*\.card-head \{[^}]*flex-wrap:\s*wrap[^}]*\}\s*\.card-head > \.grow \{[^}]*flex:\s*1 1 12rem[^}]*min-width:\s*0/);
  assert.ok(head, 'the head of a card does not wrap on a narrow screen');
});

test('the head of the logs lets the button drop under the text on a narrow screen', () => {
  const css = src('views/Logs.svelte');
  assert.match(css, /@media \(max-width: 599px\) \{\s*\.head \{[^}]*flex-wrap:\s*wrap/);
});

test('the controls of a call wrap inside a narrow screen', () => {
  const css = src('components/call/CallControls.svelte');
  assert.match(css, /@media \(max-width: 599px\) \{\s*\.bar \{[^}]*flex-wrap:\s*wrap[^}]*max-width:\s*100%/);
});

// POLISH-2: "Новый канал-трансляция" was cut off at the right of the menu on 375 px; the menu is as wide as the screen
// allows (Menu.svelte keeps it 8 px inside the window).
test('the menu of a new channel is wide enough for its longest row and still fits a 375 px screen', () => {
  const bar = src('features/chat/ChannelBar.svelte');
  const m = bar.match(/<Menu width=\{(\d+)\} label=\{\$t\('chats\.newChannel'\)\} items=\{\[\{ id: 'text'/);
  assert.ok(m, 'the menu of a new channel');
  const width = Number(m[1]);
  assert.ok(width >= 240, 'the longest row, "Новый канал-трансляция" with its icon, needs about 240 px: ' + width);
  assert.match(src('components/ui/Menu.svelte'), /Math\.min\(width, window\.innerWidth - 16\)/, 'on 375 px the menu is 359 at most');
});
