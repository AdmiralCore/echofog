import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

// A window that is hidden or throttled does not run animations: one that starts at opacity 0 and
// keeps its first frame leaves a blank chat or screen (UI-POLISH-1). Entrances only move.
test('entrance animations never start from opacity 0', () => {
  for (const f of ['features/chat/chat.css', 'views/Shell.svelte', 'features/chat/PanelHost.svelte']) {
    const frames = [...src(f).matchAll(/@keyframes\s+(chat-msg-in|view-in|ph-in)\s*\{[^@]*?\}\s*\}/g)];
    assert.ok(frames.length, f + ' has its entrance keyframes');
    for (const m of frames) assert.doesNotMatch(m[0], /opacity\s*:\s*0\s*[;}]/, f + ': ' + m[1]);
  }
  assert.doesNotMatch(src('features/chat/chat.css'), /animation:\s*chat-msg-in[^;]*\bboth\b/);
});

// protocol 2: the exits are free, so the VPN screen has a variant of every text that talks of money
test('protocol 2 texts exist in both languages and promise no payment', () => {
  const proxy = src('i18n/ns/proxy.js');
  const wallet = src('i18n/ns/wallet.js');
  for (const k of ['proxy.subtitleV2', 'proxy.autoBeforeV2', 'proxy.share.hintV2']) {
    assert.equal(proxy.split("'" + k + "'").length - 1, 2, k + ' in en and ru');
  }
  for (const k of ['wallet.subtitleV2', 'wallet.noteV2']) assert.equal(wallet.split("'" + k + "'").length - 1, 2, k);
  assert.doesNotMatch(proxy.match(/'proxy\.subtitleV2'[^\n]*/g).join(''), /продавайте|sell|pay|оплат|платить|платят/i);
});

test('the VPN screen hides prices, deposit and auto-pay on protocol 2', () => {
  const s = src('views/Proxy.svelte');
  for (const needle of ['!v2 && target && target.pricePerMb > 0', '!v2 && vpn.running && pay.active', '!v2 && !sharing.enabled && !sharing.access']) {
    assert.ok(s.includes(needle), needle);
  }
});

test('the update banner of the preview is off unless asked for', () => {
  assert.match(src('dev/mock.js'), /if \(!u\) return \{ current: '0\.1\.0', newer: false \}/);
});
