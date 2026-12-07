import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { classifyLink, linkCard, looksLikeLink, readContactBox } from '../src/lib/links.js';
import { linkCards } from '../src/lib/linkcards.js';
import { linkify } from '../src/lib/linkify.js';

// LINK-PHISH-1: somebody else's invitation to link a device, shown as a group or a contact, must not start a linking.
const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
const invite = 'echofog://link/1?d=aaaa&k=bbbb&n=cccc&e=9999999999';
const web = 'https://echofog.example/join/#' + invite;
const short = 'https://echofog.example/join/#link/1?d=aaaa&k=bbbb&n=cccc&e=9999999999';

test('a link that links a device is known for what it is, in every form', () => {
  for (const text of [invite, web, short, 'join our group ' + invite, 'ECHOFOG://LINK/1?d=a']) {
    const link = classifyLink(text);
    assert.equal(link?.kind, 'device', text);
    assert.equal(linkCard(link, null, true), 'device', text);
    assert.equal(looksLikeLink(text), true, text);
  }
  assert.deepEqual(readContactBox(invite, true), { error: 'links.deviceWarn' });
});

test('in a message it is a warning card and never a link to press', () => {
  assert.deepEqual(linkCards('hello ' + invite).map((c) => c.kind), ['device']);
  assert.equal(linkify('see ' + web).some((p) => p.href), false);
  assert.equal(linkify('see ' + short).some((p) => p.href), false);
  assert.equal(linkify('see https://example.org/a').some((p) => p.href), true);
  const bubble = read('features/chat/MessageBubble.svelte');
  assert.match(bubble, /links\.deviceWarn/);
});

test('the window of a link warns and offers nothing, and only the devices card starts a linking', () => {
  const dlg = read('components/OpenLink.svelte');
  assert.match(dlg, /card === 'device'/);
  assert.match(dlg, /links\.deviceWarn/);
  assert.doesNotMatch(dlg, /LinkDeviceScan|LinkDeviceConfirm/);
});

test('the yes takes the digits typed from the new device, and says what is given away', () => {
  const card = read('components/DevicesCard.svelte');
  assert.match(card, /bind:value=\{typed\}/);
  assert.match(card, /App\.LinkDeviceConfirm\(yes, typed, password\)/);
  assert.doesNotMatch(card, /<strong>\{code\}<\/strong>/); // the digits are not shown here to be waved through
  assert.match(card, /devices\.warn/);
  const ns = read('i18n/ns/devices.js');
  assert.match(ns, /ВЕСЬ ваш аккаунт/);
  assert.match(ns, /ENTIRE account/);
});

// the window gets the text of the core's UserMessage, not its internal error: both the card and the mock speak it
test('wrong digits are told apart by the text the core sends', () => {
  const said = 'Цифры не совпадают — проверьте код на другом устройстве';
  // the card knows it in either language
  const known = /digits don.t match|Цифры не совпадают/i;
  assert.ok(read('components/DevicesCard.svelte').includes(known.toString()));
  assert.match(said, known);
  assert.match('The digits don’t match — check the code on the other device', known);
  assert.ok(read('dev/mock.js').includes(said));
});

test('the join box warns about an invitation to link a device', () => {
  assert.match(read('views/Chats.svelte'), /link\?\.kind !== 'group' && link\?\.kind !== 'device'/);
});
