import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { classifyLink, linkProblem, looksLikeLink } from '../src/lib/links.js';
import links from '../src/lib/i18n/ns/links.js';

// ENTRY-LINK-OPEN-1: a node line (the entry-node format of Settings > Network > Entry nodes) pasted
// into "Open an EchoFog link" is offered as "Add an entry node?", not called a link of another app.
// Documentation addresses only (RFC 5737); the build carries no entry node of its own.
const MASK = 'ab'.repeat(32);
const DEVICE = 'cd'.repeat(32);
const NOISE = `noise3://203.0.113.10:443?mask=${MASK}`;
const QUIC = `reality2-quic://203.0.113.10:443?mask=${MASK}&sni=www.example.org`;
const TCP = `reality2-tcp://203.0.113.10:443?mask=${MASK}&sni=www.example.org&device=${DEVICE}`;

const openLinkView = readFileSync(new URL('../src/lib/components/OpenLink.svelte', import.meta.url), 'utf8');

test('a node line of each suite is an entry, not a foreign link', () => {
  for (const line of [NOISE, QUIC, TCP]) {
    const c = classifyLink(line);
    assert.equal(c?.kind, 'entry', line);
    assert.equal(c.text, line);
    assert.equal(linkProblem(line), '', `${line} is not a problem`);
    assert.equal(looksLikeLink(line), true, `${line} opens the dialog when pasted`);
  }
});

test('text that only looks like a node line is not an entry', () => {
  assert.equal(classifyLink('noise3://'), null);
  assert.equal(classifyLink('noise3://203.0.113.10:443 ?mask=' + MASK), null, 'a space inside the line');
  assert.notEqual(classifyLink(`foo3://203.0.113.10:443?mask=${MASK}`)?.kind, 'entry', 'an unknown suite');
  assert.equal(linkProblem(`foo3://203.0.113.10:443?mask=${MASK}`), 'foreign');
});

test('the dialog offers a node line as a question with its host and an add button', () => {
  assert.match(openLinkView, /link\.kind === 'entry'/, 'the dialog must know the entry kind');
  assert.match(openLinkView, /\$t\('links\.entryAsk'\)/, 'the question "Add an entry node?"');
  assert.match(openLinkView, /\$t\('links\.addEntry'\)/, 'the add button');
  assert.match(openLinkView, /kind === 'entry'[\s\S]*?App\.AddBootstrapNode\(link\.text\)/, 'the add goes to AddBootstrapNode');
  assert.match(openLinkView, /\$t\('links\.kind\.entry'\)/, 'the kind label');
});

test('the build has no entry node of its own', () => {
  const found = [];
  const walk = (dir) => {
    for (const name of readdirSync(dir)) {
      const p = `${dir}/${name}`;
      if (statSync(p).isDirectory()) walk(p);
      else if (/\.(js|svelte)$/.test(name)) {
        const s = readFileSync(p, 'utf8');
        // a concrete address (an IP) or a 64-hex key in a line: the placeholders "host:443" are fine
        const addr = /(noise3|reality2-quic|reality2-tcp):\/\/(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|\[[0-9a-f:]+\])/i;
        if (addr.test(s) || /mask=[0-9a-f]{64}/i.test(s)) found.push(p);
      }
    }
  };
  walk(fileURLToPath(new URL('../src', import.meta.url)));
  assert.deepEqual(found, []);
});

test('the entry texts are in Russian and English, in a neutral form', () => {
  for (const k of ['links.kind.entry', 'links.entryAsk', 'links.addEntry']) {
    assert.ok(links.en[k], `en ${k}`);
    assert.ok(links.ru[k], `ru ${k}`);
    assert.match(links.ru[k], /[А-Яа-яЁё]/, k);
    assert.doesNotMatch(links.ru[k], /(^|[^А-Яа-яЁё])(вы|Вы|ваш[а-я]*|Ваш[а-я]*|сделал[а-я]*|нажал[а-я]*)([^А-Яа-яЁё]|$)/, k);
  }
  assert.equal(links.en['links.entryAsk'], 'Add an entry node?');
  assert.equal(links.ru['links.entryAsk'], 'Добавить узел входа?');
});
