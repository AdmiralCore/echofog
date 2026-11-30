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

// LINK-DROP-UI-1: the window says why there is no connection and what to do about it.
const selfCard = readFileSync(new URL('../src/lib/features/chat/SelfCard.svelte', import.meta.url), 'utf8');
const LINK_TEXT = {
  en: {
    'shell.noEntry': 'No entry node. Add a node line in Settings → Network → Entry nodes',
    'net.reason.backoff': 'The node did not answer recently, we will try again later',
    'net.reason.path-limit': 'Too many attempts, waiting',
    'net.reason.rejected': 'The node refused entry — check the link or the pass',
    'net.reason.need-relay': 'The direct path is closed by country rules, a relay node is needed',
    'net.reason.no-carrier': 'No suitable way to connect — check the country in Settings',
  },
  ru: {
    'shell.noEntry': 'Нет узла для входа. Добавьте строку узла в Настройках → Сеть → Узлы входа',
    'net.reason.backoff': 'Узел недавно не ответил, повторим позже',
    'net.reason.path-limit': 'Слишком много попыток, ждём',
    'net.reason.rejected': 'Узел отказал во входе — проверьте ссылку или пропуск',
    'net.reason.need-relay': 'Прямой путь закрыт правилами страны, нужен узел-посредник',
    'net.reason.no-carrier': 'Нет подходящего способа связи — проверьте страну в Настройках',
  },
};

test('no-entry is a state of its own, not offline', () => {
  assert.equal(netState({ state: 'no-entry' }), 'no-entry');
});

test('no-entry and the five new failure classes read as sentences in ru and en', () => {
  for (const lang of ['en', 'ru']) {
    for (const [k, text] of Object.entries(LINK_TEXT[lang])) {
      assert.equal(shell[lang][k], text, `${lang} ${k}`);
    }
  }
  assert.equal(netText({ state: 'no-entry' }, tFor('en')), LINK_TEXT.en['shell.noEntry']);
  assert.equal(netText({ state: 'no-entry' }, tFor('ru')), LINK_TEXT.ru['shell.noEntry']);
  for (const cls of ['backoff', 'path-limit', 'rejected', 'need-relay', 'no-carrier']) {
    for (const state of ['offline', 'connecting']) {
      assert.equal(netText({ state, reason: cls }, tFor('en')), LINK_TEXT.en['net.reason.' + cls], `en ${state} ${cls}`);
      assert.equal(netText({ state, reason: cls }, tFor('ru')), LINK_TEXT.ru['net.reason.' + cls], `ru ${state} ${cls}`);
    }
  }
});

test('an unknown failure class still reads as before', () => {
  assert.equal(netText({ state: 'offline', reason: 'martian' }, tFor('en')), netText({ state: 'offline' }, tFor('en')));
  assert.equal(netText({ state: 'connecting', reason: 'martian' }, tFor('en')), netText({ state: 'connecting' }, tFor('en')));
});

test('the no-entry and new class texts are Russian and neutral, with an English twin', () => {
  for (const k of Object.keys(LINK_TEXT.ru)) assert.ok(shell.ru[k], `ru has ${k}`);
  for (const [k, v] of Object.entries(shell.ru)) {
    if (!/^(shell\.noEntry$|net\.reason\.(backoff|path-limit|rejected|need-relay|no-carrier)$)/.test(k)) continue;
    assert.match(v, /[А-Яа-яЁё]/, k);
    assert.doesNotMatch(v, /(^|[^А-Яа-яЁё])(вы|Вы|ваш[а-я]*|Ваш[а-я]*|сделал[а-я]*|нажал[а-я]*)([^А-Яа-яЁё]|$)/, k);
    assert.ok(shell.en[k], `en twin of ${k}`);
  }
});

test('the you card offers a way from no-entry to the entry nodes in Settings', () => {
  assert.match(selfCard, /netState\(\$netStatus\) === 'no-entry'/, 'the card must react to no-entry');
  assert.match(selfCard, /focus\.set\('bootstrap'\)/, 'the link must open the entry-node part');
  assert.match(selfCard, /view\.set\('settings'\)/, 'the link must open Settings');
  assert.ok(shell.ru['shell.noEntryOpen'] && shell.en['shell.noEntryOpen'], 'the link has ru and en text');
});

test('the shell refreshes the status on a link-state event as well as on its poll', () => {
  assert.match(shellView, /on\('v2:link'/, 'the shell must listen to v2:link');
});

// LINK-DROP-UI-1 (accept note): the pauses run from 2 minutes to 30, so the text does not name a minute
test('the backoff text does not promise a fixed minute', () => {
  for (const lang of ['en', 'ru']) {
    assert.doesNotMatch(shell[lang]['net.reason.backoff'], /minute|минут/i, lang);
  }
});
