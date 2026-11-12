import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { netStatus, netState, netText } from '../src/lib/stores/net.js';
import shell from '../src/lib/i18n/ns/shell.js';

const shellView = readFileSync(new URL('../src/lib/views/Shell.svelte', import.meta.url), 'utf8');

// A tiny stand-in for $t that reads the shell namespace only: the real store needs Vite's
// import.meta.glob to collect the namespaces.
const tFor = (lang) => (key, params) => {
  let v = shell[lang][key];
  if (v === undefined) return key;
  if (typeof v === 'object') v = v.other ?? v.many ?? v.one ?? '';
  if (params) v = v.replace(/\{(\w+)\}/g, (m, k) => (params[k] !== undefined ? String(params[k]) : m));
  return v;
};

test('the network store carries the three states', () => {
  let v;
  netStatus.subscribe((x) => (v = x))();
  assert.equal(netState(v), 'offline');
  assert.equal(netState({ state: 'connecting' }), 'connecting');
  assert.equal(netState({ state: 'connected' }), 'connected');
  assert.equal(netState({ status: 'ONLINE' }), 'connected', 'the old ONLINE status still reads as connected');
});

test('the status line names the state and the reason class', () => {
  assert.equal(netText({ state: 'offline', reason: 'network' }, tFor('en')), 'Offline — no network');
  assert.equal(netText({ state: 'connected', peerCount: 2 }, tFor('en')), '2 peers');
  assert.match(netText({ state: 'connecting', reason: 'timeout' }, tFor('en')), /Connecting.*timeout/i);
  assert.match(netText({ state: 'connecting', reason: 'timeout' }, tFor('ru')), /Подключение.*время/i);
  assert.match(netText({ state: 'offline', reason: 'network' }, tFor('ru')), /Не в сети.*нет сети/);
  assert.match(netText({ state: 'offline', reason: 'background' }, tFor('ru')), /Не в сети.*пауза/i);
});

test('the shell reads the three-state status, not the legacy ONLINE flag', () => {
  assert.match(shellView, /netState\(net\)/, 'the shell must use the new state');
  assert.doesNotMatch(shellView, /net\.status === 'ONLINE'/, 'the legacy ONLINE flag is not the state');
});

test('the reasons and states are Russian and English, in a neutral form', () => {
  const keys = ['shell.connecting', 'shell.connectingWhy', 'shell.offline', 'shell.offlineWhy'];
  for (const lang of ['en', 'ru']) {
    for (const k of keys) assert.ok(shell[lang][k], `${lang} ${k}`);
    for (const cls of ['network', 'policy', 'proxy', 'no-answer', 'timeout', 'bad-entry', 'background', 'other']) {
      assert.ok(shell[lang]['net.reason.' + cls], `${lang} net.reason.${cls}`);
    }
  }
  for (const [k, v] of Object.entries(shell.ru)) {
    if (!/^(shell\.(connecting|connectingWhy|offline|offlineWhy)|net\.reason\.)/.test(k)) continue;
    assert.match(v, /[А-Яа-яЁё]/, k);
    assert.doesNotMatch(v, /(^|[^А-Яа-яЁё])(вы|Вы|ваш[а-я]*|Ваш[а-я]*|сделал[а-я]*|нажал[а-я]*)([^А-Яа-яЁё]|$)/, k);
  }
});
