import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { classifyLink, fromWebLink, looksLikeLink, webLinkOf, joinInfo, MAX_LINK } from '../src/lib/links.js';
import * as L from '../src/lib/links.js';

const CARD = 'A'.repeat(300);
const V2 = `echofog://join?v=2&card=${CARD}`;
const V2_INVITE = `echofog://join?v=2&card=${CARD}&s=${'B'.repeat(43)}`;

test('a v2 contact link is a join link of version 2 without a secret', () => {
  assert.equal(classifyLink(V2)?.kind, 'join');
  assert.deepEqual(joinInfo(V2), { version: 2, hasSecret: false });
});

test('a v2 invitation carries a secret', () => {
  assert.equal(classifyLink(V2_INVITE)?.kind, 'join');
  assert.deepEqual(joinInfo(V2_INVITE), { version: 2, hasSecret: true });
});

test('the slash form of the scheme is the same link', () => {
  const slash = `echofog://join/?v=2&card=${CARD}`;
  assert.equal(classifyLink(slash)?.text, V2);
  assert.deepEqual(joinInfo(slash), { version: 2, hasSecret: false });
});

test('the https page form opens the same link', () => {
  const web = `https://join.example.org/join/#join?v=2&card=${CARD}&s=XYZ`;
  const c = classifyLink(web);
  assert.equal(c?.kind, 'join');
  assert.equal(c.text, `echofog://join?v=2&card=${CARD}&s=XYZ`);
  assert.deepEqual(joinInfo(web), { version: 2, hasSecret: true });
  // percent-encoded on the way
  assert.equal(classifyLink(`https://h/join/#${encodeURIComponent(V2)}`)?.kind, 'join');
});

test('a link inside words and with trailing punctuation', () => {
  assert.equal(fromWebLink(`Join me: ${V2}.`), V2);
  assert.equal(fromWebLink(`(${V2_INVITE}), please`), V2_INVITE);
  assert.ok(looksLikeLink(`see ${V2}`));
});

test('a link copied from a terminal with line breaks is the same link', () => {
  // a terminal wraps a long line: every 60 characters a break lands inside the link
  const brk = (s, n) => s.replace(new RegExp(`(.{${n}})`, 'g'), '$1\n');
  assert.equal(classifyLink(brk(V2_INVITE, 60))?.text, V2_INVITE);
  assert.deepEqual(joinInfo(brk(V2_INVITE, 60)), { version: 2, hasSecret: true });
  // a terminal may wrap with a space instead of a break
  assert.equal(classifyLink(brk(V2_INVITE, 60).replace(/\n/g, ' '))?.text, V2_INVITE);
  // the https form keeps its shape after the breaks are taken out
  const web = `https://join.example.org/join/#join?v=2&card=${CARD}&s=XYZ`;
  const c = classifyLink(brk(web, 70));
  assert.equal(c?.kind, 'join');
  assert.equal(c.text, `echofog://join?v=2&card=${CARD}&s=XYZ`);
  // other text is left as it is
  assert.equal(fromWebLink('hello world'), 'hello world');
});

test('only the https page form is a join link', () => {
  const web = `https://join.example.org/join/#join?v=2&card=${CARD}&s=XYZ`;
  const http = web.replace('https://', 'http://');
  // the core takes the https page only: http:// is other text to the app too
  assert.equal(classifyLink(http), null);
  assert.equal(fromWebLink(http), http);
  const brk = (s, n) => s.replace(new RegExp(`(.{${n}})`, 'g'), '$1\n');
  assert.equal(fromWebLink(brk(http, 70)), brk(http, 70));
  // the https form still is a join link, also after the breaks are taken out
  assert.equal(classifyLink(brk(web, 70))?.kind, 'join');
});

test('a v1 join link is version 1', () => {
  assert.deepEqual(joinInfo('echofog://join?id=' + 'a'.repeat(64) + '&addr=1.2.3.4:5'), { version: 1, hasSecret: false });
  assert.deepEqual(joinInfo('echofog://join?id=' + 'a'.repeat(64) + '&token=abc'), { version: 1, hasSecret: true });
});

test('a link of a version this build does not know is reported as such', () => {
  assert.deepEqual(joinInfo(`echofog://join?v=3&card=${CARD}`), { version: 3, hasSecret: false });
  assert.deepEqual(joinInfo(`echofog://join?v=x&card=${CARD}`), { version: 0, hasSecret: false });
});

test('other text has no join info', () => {
  for (const s of ['', '   ', 'hello', 'echofog://relay/1.2.3.4:5/' + 'a'.repeat(64), 'fogroup2:abc', null, undefined, 42]) {
    assert.equal(joinInfo(s), null, String(s));
  }
});

test('a link above the size limit is not a link', () => {
  assert.equal(MAX_LINK, 16 * 1024);
  const huge = `echofog://join?v=2&card=${'A'.repeat(MAX_LINK)}`;
  assert.equal(classifyLink(huge), null);
  assert.equal(joinInfo(huge), null);
  assert.equal(looksLikeLink(huge), false);
  const fits = `echofog://join?v=2&card=${'A'.repeat(MAX_LINK - 'echofog://join?v=2&card='.length)}`;
  assert.equal(classifyLink(fits)?.kind, 'join');
});

test('the https form of a link is made from the app form', () => {
  assert.ok(webLinkOf(V2).endsWith('#join?v=2&card=' + CARD));
});

// ---- a group link: one invitation in every form the app meets ---------------------------------
const GROUP_DATA = Buffer.from(JSON.stringify({
  g: { id: 'team', t: 'Команда' }, n: '0123456789abcdef0123456789abcdef', e: 0, i: 'ab', s: '',
})).toString('base64url');
const GROUP_APP = `echofog-group:2:${GROUP_DATA}`;
const GROUP_WEB = `https://join.example.org/join/#group/${GROUP_DATA}`;
const GROUP_WEB_SHORT = `https://join.example.org/#g/${GROUP_DATA}`;

test('every form of a group link is the same group link', () => {
  for (const s of [GROUP_APP, `echofog://group/${GROUP_DATA}`, GROUP_WEB, GROUP_WEB_SHORT, `Join: ${GROUP_APP}.`]) {
    const c = classifyLink(s);
    assert.equal(c?.kind, 'group', s);
    assert.equal(c.text, GROUP_APP, s);
  }
  assert.equal(fromWebLink(`echofog://group/${GROUP_DATA}`), GROUP_APP);
  assert.equal(fromWebLink(GROUP_WEB), GROUP_APP);
  assert.ok(looksLikeLink(GROUP_WEB));
  assert.ok(looksLikeLink(`see ${GROUP_APP}`));
});

test('a group link has its browser form, and both forms give it back', () => {
  const web = webLinkOf(GROUP_APP);
  assert.ok(web.startsWith('https://') && web.endsWith('/join/#group/' + GROUP_DATA), web);
  assert.equal(webLinkOf(`echofog://group/${GROUP_DATA}`), web);
  assert.equal(classifyLink(web)?.text, GROUP_APP);
});

test('a damaged, a long and a foreign link each have their own text', () => {
  const truncated = GROUP_APP.slice(0, GROUP_APP.length - 5);
  assert.equal(classifyLink(truncated), null);
  assert.equal(L.linkProblem(truncated), 'damaged');
  assert.ok(looksLikeLink(truncated), 'a damaged group link still opens the dialog that explains it');
  assert.equal(L.linkProblem(`https://join.example.org/join/#group/${GROUP_DATA.slice(0, 10)}`), 'damaged');
  assert.equal(L.linkProblem('echofog://what'), 'damaged');
  assert.equal(L.classifyLink('echofog://what'), null);
  assert.equal(L.MAX_GROUP_LINK, 4 * 1024);
  const long = GROUP_APP + 'A'.repeat(L.MAX_GROUP_LINK);
  assert.equal(L.linkProblem(long), 'long');
  assert.equal(classifyLink(long), null);
  assert.equal(L.linkProblem('https://example.com/page'), 'foreign');
  assert.equal(L.linkProblem('hello'), 'unknown');
  assert.equal(L.linkProblem(''), '');
});

test('a damaged relay or contact link still opens the dialog that explains it', () => {
  const peer = 'a'.repeat(64);
  const relay = `echofog://relay/1.2.3.4:443/${peer}`;
  assert.equal(classifyLink(relay)?.kind, 'node');
  const relayBad = relay.slice(0, -5);
  assert.equal(classifyLink(relayBad), null);
  assert.equal(L.linkProblem(relayBad), 'damaged');
  assert.ok(looksLikeLink(relayBad), 'a damaged relay link opens the dialog, which says what is missing');

  // the https page form of a relay link, damaged the same way
  const relayWeb = `https://join.example.org/join/#relay/1.2.3.4:443/${peer}`;
  assert.equal(classifyLink(relayWeb)?.kind, 'node');
  const relayWebBad = relayWeb.slice(0, -5);
  assert.equal(classifyLink(relayWebBad), null);
  assert.equal(L.linkProblem(relayWebBad), 'damaged');
  assert.ok(looksLikeLink(relayWebBad));

  const data = Buffer.from(JSON.stringify({ n: 'Аня', k: peer })).toString('base64url');
  for (const form of [`fogcontact1:${data}`, `echofog://contact/${data}`]) {
    assert.equal(classifyLink(form)?.kind, 'contact', form);
    const bad = form.slice(0, -5);
    assert.equal(classifyLink(bad), null, bad);
    assert.equal(L.linkProblem(bad), 'damaged', bad);
    assert.ok(looksLikeLink(bad), 'a damaged contact link opens the dialog, which says what is missing');
  }

  // other text and a foreign scheme are not EchoFog links (the dialog would say so), so a paste of
  // them stays where it is; so does a link above the size limit
  for (const s of ['hello', 'ftp://example.com/x', 'whatsapp://send?text=hi']) {
    assert.equal(looksLikeLink(s), false, s);
  }
  assert.equal(looksLikeLink(`echofog://relay/${'a'.repeat(MAX_LINK)}`), false);
  assert.equal(L.linkProblem('ftp://example.com/x'), 'foreign');
  assert.equal(L.linkProblem('hello'), 'unknown');
});

test('a truncated join link still opens the dialog that explains it', () => {
  // a join link cut to its first words: the dialog opens and names the characters that are missing
  for (const bad of ['echofog://join', 'echofog://join/', 'echofog://join?']) {
    assert.equal(classifyLink(bad), null, bad);
    assert.equal(L.linkProblem(bad), 'damaged', bad);
    assert.ok(looksLikeLink(bad), 'a truncated join link opens the dialog');
  }
  // the group forms keep working as they did
  assert.equal(classifyLink(GROUP_APP)?.kind, 'group');
  assert.equal(classifyLink(GROUP_WEB)?.kind, 'group');
  assert.ok(looksLikeLink(`echofog-group:2:${GROUP_DATA.slice(0, 10)}`));
});

test('the open-link window tells a damaged link from a foreign one', () => {
  const open = readFileSync(new URL('../src/lib/components/OpenLink.svelte', import.meta.url), 'utf8');
  assert.match(open, /linkProblem/);
  assert.match(open, /links\.damaged/);
  assert.match(open, /links\.tooLong/);
  assert.match(open, /links\.foreign/);
  // a group file without a password opens with the password field empty
  assert.doesNotMatch(open, /disabled=\{\!\!busy \|\| \!filePass\}/);
});

// A parser that takes text from anywhere must never throw and never return an unbounded value.
test('random text never breaks the parsers', () => {
  let seed = 12345;
  const rnd = (n) => { seed = (seed * 1103515245 + 12345) & 0x7fffffff; return seed % n; };
  const pieces = ['echofog://', 'join', '/?', '?', '&', 'v=2', 'card=', 's=', 'https://', '#', '%', '%3A', '%zz', ' ', '\n', '\u0000', 'fogroup2:', 'fogcontact1:', 'relay/', 'A', '=', '.', ')', '»', '‮', '😀'];
  for (let i = 0; i < 20000; i++) {
    let s = '';
    for (let k = rnd(12); k >= 0; k--) s += pieces[rnd(pieces.length)];
    if (rnd(50) === 0) s += 'A'.repeat(rnd(20000));
    const c = classifyLink(s);
    const j = joinInfo(s);
    looksLikeLink(s);
    fromWebLink(s);
    if (c) {
      assert.ok(c.text.length <= MAX_LINK, 'bounded');
      assert.ok(['join', 'node', 'contact', 'group'].includes(c.kind));
    }
    if (j) assert.ok(Number.isInteger(j.version) && j.version >= 0);
  }
});
