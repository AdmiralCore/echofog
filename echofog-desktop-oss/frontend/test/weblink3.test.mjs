import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { classifyLink, fromWebLink, webLinkOf } from '../src/lib/links.js';

// SPACE-WEBLINK-3: the https form of a space invitation :2 and :3, there and back, a 2.2 thousand
// character one included, and what the join page does with the data.

const data = (pad) => Buffer.from(JSON.stringify({ g: 'ab'.repeat(32), c: { card: 'A'.repeat(pad) } })).toString('base64url');
const LONG = data(1600); // about 2.2 thousand characters
const V2 = `echofog-group:2:${LONG}`;
const V3 = `echofog-group:3:${LONG}`;

test('an invitation of about 2.2 thousand characters goes to https and back, :2 and :3', () => {
  assert.ok(LONG.length > 2100 && LONG.length < 2400, `length ${LONG.length}`);
  for (const link of [V2, V3]) {
    const web = webLinkOf(link);
    assert.match(web, /^https:\/\/[^#]+\/join\/#group\//);
    assert.equal(web.includes('v3_'), link === V3);
    assert.equal(fromWebLink(web), link);
    assert.equal(webLinkOf(web), web);
    assert.equal(classifyLink(web)?.text, link);
  }
});

test('a page of another host is read the same way, and rubbish is not a link', () => {
  const other = `https://join.example.org/e/join/#group/v3_${LONG}`;
  assert.equal(fromWebLink(other), V3);
  for (const bad of ['', 'https://example.org/join/#group/', 'https://example.org/join/#group/v3_', `https://example.org/join/#group/v3_${LONG}%%`, 'echofog-group:3:', 'echofog-group:4:abc']) {
    assert.equal(classifyLink(bad), null, bad);
    assert.equal(webLinkOf(bad), '', bad);
  }
});

test('the join page takes the v3_ data and hands the app the :3 form', () => {
  const page = readFileSync(new URL('../../../site/join/index.html', import.meta.url), 'utf8');
  const m = /var isGroup = (\/\^group[^;]*\/)\.test\(frag\);/.exec(page);
  assert.ok(m, 'the page checks a group link by a pattern');
  const re = eval(m[1]);
  assert.ok(re.test(`group/v3_${LONG}`), 'v3_ data passes');
  assert.ok(re.test(`group/${LONG}`), ':2 data passes');
  assert.ok(!re.test('group/v3_ab cd') && !re.test('group/'), 'the page follows no other text');
  // what the page puts in "open": the app reads it as :3
  assert.equal(fromWebLink(`echofog://group/v3_${LONG}`), V3);
});
