import { test } from 'node:test';
import assert from 'node:assert/strict';
import { linkCards, onlyLinks, openCard, shortId } from '../src/lib/linkcards.js';
import { makeContactLink } from '../src/lib/contact.js';

// CHAT-LINK-CARDS-1: a link of EchoFog in a message is a card, not a long string. These are the forms it knows.
const data = Buffer.from(JSON.stringify({ g: 'grp1', n: 'Team' })).toString('base64url');
const KEY = 'ab'.repeat(32);
const contact = makeContactLink('Anna', KEY);
const join = 'echofog://join?v=2&a=1.2.3.4:5000&id=' + 'cd'.repeat(16);

test('every form of a group invitation is a group card', () => {
  for (const t of ['echofog-group:2:' + data, 'echofog-group:3:' + data, 'echofog://group/' + data,
    'https://admiralcore.github.io/echofog/join/#group/' + data, 'https://x.example/join/#g/' + data]) {
    const c = linkCards(t);
    assert.equal(c.length, 1, t);
    assert.equal(c[0].kind, 'group', t);
    assert.match(c[0].link, /^echofog-group:[23]:/);
  }
});

test('a contact link carries its name, a join link is a join card', () => {
  const c = linkCards(contact);
  assert.deepEqual([c[0].kind, c[0].name, c[0].id], ['contact', 'Anna', shortId(KEY)]);
  assert.equal(shortId(KEY), 'abababab');
  assert.equal(linkCards('echofog://contact/' + contact.slice('fogcontact1:'.length))[0].kind, 'contact');
  const j = linkCards(join);
  assert.equal(j[0].kind, 'join');
  assert.equal(j[0].link, join);
  assert.equal(linkCards('https://admiralcore.github.io/echofog/join/#' + join.slice('echofog://'.length))[0].kind, 'join');
});

test('rubbish and damaged links give no card', () => {
  for (const t of ['', 'hello', 'echofog-group:2:', 'echofog-group:2:!!', 'echofog-group:2:AAAAAAAAAAAA', 'fogcontact1:zz',
    'https://example.com/page', 'ab'.repeat(32), null, undefined]) {
    assert.deepEqual(linkCards(t), [], String(t));
  }
});

test('a link among words is a card and the words stay; two links are two cards, one link twice is one', () => {
  const g = 'echofog-group:2:' + data;
  assert.equal(linkCards('join us: ' + g + ' please').length, 1);
  assert.equal(onlyLinks('join us: ' + g + ' please'), false);
  assert.deepEqual(linkCards(g + '\n' + contact).map((c) => c.kind), ['group', 'contact']);
  assert.equal(linkCards(g + ' ' + g).length, 1);
  assert.equal(onlyLinks(g + '\n' + contact), true);
  assert.equal(onlyLinks(g + '.'), true, 'a dot after it');
  assert.equal(onlyLinks(''), false);
});

test('the button opens the link through the same window as "Open a link"', () => {
  const seen = [];
  const [c] = linkCards(contact);
  openCard(c, (text) => seen.push(text));
  assert.deepEqual(seen, [contact]);
});

test('the long string is left out of the text a card stands for, the words stay', async () => {
  const { withoutCardLinks } = await import('../src/lib/linkcards.js');
  const g = 'echofog-group:2:' + data;
  assert.equal(withoutCardLinks('join us: ' + g + ' please'), 'join us: please');
  assert.equal(withoutCardLinks('see https://example.com/a#b'), 'see https://example.com/a#b', 'other links stay');
  assert.equal(withoutCardLinks('join ' + g, false), 'join ' + g, 'a group card not on screen: the link stays');
  assert.equal(withoutCardLinks('hello'), 'hello');
});
