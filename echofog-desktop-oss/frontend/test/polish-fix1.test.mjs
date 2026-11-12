import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

// E3/L2: the protocol is asked once, at the start of the session, and the answer is there before the
// app screen. Asking it again on every refresh (15 s) or in the first frame of a screen would leave
// protocol 2 showing v1 prices and the deposit for a moment.
test('the protocol is read once at start, before the app screen', () => {
  const session = src('stores/session.js');
  assert.match(session, /import \{[^}]*loadProtocol[^}]*\} from '\.\/protocol\.js'/);
  const start = session.slice(session.indexOf('async function start()'));
  assert.ok(start.indexOf('await loadProtocol()') >= 0, 'start() reads the protocol');
  assert.ok(
    start.indexOf('await loadProtocol()') < start.indexOf("screen.set('app')"),
    'the protocol is known before the app screen'
  );
});

test('the VPN and wallet screens do not ask for the protocol again', () => {
  for (const f of ['views/Proxy.svelte', 'views/Wallet.svelte']) {
    assert.doesNotMatch(src(f), /loadProtocol/, f + ' does not call loadProtocol');
  }
});

test('while the protocol is unknown no paid block is drawn: prices and the deposit wait for the answer', () => {
  const protocol = src('stores/protocol.js');
  assert.match(protocol, /export const protocolKnown = writable\(false\)/);
  assert.match(protocol, /derived\(\[isV2, protocolKnown\]/);
  assert.match(protocol, /=>\s*known\s*&&\s*!v2/, 'paid blocks need a known protocol 1');
  // the VPN screen draws every money block under !v2, so v2 means "do not draw money"
  assert.match(src('views/Proxy.svelte'), /\$: v2 = !\$showPaid;/);
  const wallet = src('views/Wallet.svelte');
  assert.match(wallet, /\{#if \$showPaid\}<VaultCard/, 'the deposit waits for the protocol');
  assert.match(wallet, /\{#if support\.available && \$showPaid\}/, 'the support block waits for the protocol');
});

// L1: the history line tells how long the exit served the session, not how much it earned.
test('the exit history says the exit served the session', () => {
  const proxy = src('i18n/ns/proxy.js');
  const ru = proxy.slice(proxy.indexOf('  ru: {'));
  assert.doesNotMatch(ru, /'proxy\.hist\.ready':[^\n]*заработал/);
  assert.match(ru, /'proxy\.hist\.ready': 'обслужил за \{s\} с'/);
  const en = proxy.slice(0, proxy.indexOf('  ru: {'));
  assert.match(en, /'proxy\.hist\.ready': 'served in \{s\} s'/);
});

// L6: a transition the shell uses but does not import falls back to nothing (Svelte warns
// "'fly' is not defined") and the notification banner appears without its animation.
test('every transition of the shell is imported', () => {
  const shell = src('views/Shell.svelte');
  const used = [...shell.matchAll(/\btransition:(\w+)\s*=/g)].map((m) => m[1]);
  assert.ok(used.length, 'the shell animates its banners');
  const imported = shell.match(/import\s*\{([^}]*)\}\s*from\s*'svelte\/transition'/)?.[1] || '';
  for (const name of new Set(used)) {
    assert.match(imported, new RegExp('\\b' + name + '\\b'), name + ' is imported from svelte/transition');
  }
});
