import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import protocol from '../src/lib/i18n/ns/protocol.js';

// CONTACT-LINK-ANY-1 (fix 3): protocol 2 takes no proxy or Tor yet, so with them it starts no network;
// the window says why and how to get out of it.
const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
const appFile = (p) => readFileSync(new URL('../../' + p, import.meta.url), 'utf8');

test('the window learns from the core that the network was not started', () => {
  assert.match(appFile('app_protocol.go'), /Blocked\s+bool\s+`json:"blocked"`/);
  assert.match(appFile('app_protocol.go'), /Blocked: n\.V2Blocked\(\)/);
  const store = src('stores/protocol.js');
  assert.match(store, /export const v2Blocked = writable\(false\)/);
  assert.match(store, /v2Blocked\.set\(!!st\?\.blocked\)/);
});

test('the note says it in the words of the order, in both languages', () => {
  assert.equal(protocol.ru['protocol.blocked'],
    'В протоколе 2 прокси и Tor пока не поддерживаются: сеть не запущена, чтобы не раскрыть адрес. Отключите прокси или выберите протокол 1. Изменение применяется после перезапуска EchoFog.');
  assert.equal(protocol.en['protocol.blocked'],
    'Protocol 2 does not support a proxy or Tor yet: the network is not started, so that the address is not shown. Turn the proxy off or choose protocol 1. The change applies after EchoFog is restarted.');
});

test('the app shows the note while the network is not started, and it cannot be closed', () => {
  const shell = src('views/Shell.svelte');
  const block = /\{#if \$v2Blocked\}([\s\S]*?)\{\/if\}/.exec(shell)?.[1] || '';
  assert.match(block, /role="alert"/);
  assert.match(block, /\$t\('protocol\.blocked'\)/);
  assert.match(block, /view\.set\('settings'\)/);
  assert.doesNotMatch(block, /off-x/, 'no close button');
});

test('the "Me" panel gives the reason instead of a failed link', () => {
  const chatsView = src('views/Chats.svelte');
  assert.match(chatsView, /if \(\$v2Blocked\) \{ v2Link = null; linkNote = \$t\('protocol\.blocked'\); return; \}/);
});

test('the proxy and anonymity cards warn on protocol 2 before the proxy is set', () => {
  for (const f of ['components/ProxyCard.svelte', 'components/AnonymityCard.svelte']) {
    assert.match(src(f), /\{#if \$isV2\}<p [^>]*>\{\$t\('protocol\.egressNote'\)\}<\/p>\{\/if\}/, f);
  }
  assert.match(protocol.ru['protocol.egressNote'], /протоколе 2 прокси и Tor пока не поддерживаются/);
  assert.match(protocol.en['protocol.egressNote'], /Protocol 2 does not support a proxy or Tor yet/);
});
