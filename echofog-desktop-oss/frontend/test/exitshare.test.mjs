import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { EXIT_FORM_APP, EXIT_FORM_WEB, QR_FILE, exitLinkValue, isOneLine, shareLinkValue, shareMessage } from '../src/lib/exitshare.js';
import { classifyLink, fromWebLink, joinInfo } from '../src/lib/links.js';
import { linkify } from '../src/lib/linkify.js';
import proxy from '../src/lib/i18n/ns/proxy.js';

// EXIT-SHARE-1: the link of this computer's exit reaches people whole, in the form they can use.

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
const CARD = 'A'.repeat(300);
const APP_LINK = `echofog://join?v=2&card=${CARD}`;
const WEB_LINK = `https://join.example.org/join/#join?v=2&card=${CARD}`;
const INFO = { link: APP_LINK, web: WEB_LINK };

// The copy button puts exactly what GetExitLink answers on the clipboard: one line, no wraps or
// spaces, and the https form is the one messengers make tappable. `v2 link check` accepts both.
test('copy takes exactly GetExitLink, one line, https by default', () => {
  assert.equal(exitLinkValue(INFO, EXIT_FORM_WEB), WEB_LINK);
  assert.equal(exitLinkValue(INFO), WEB_LINK, 'https is the default form');
  assert.equal(exitLinkValue(INFO, EXIT_FORM_APP), APP_LINK);
  assert.equal(exitLinkValue({ link: APP_LINK, web: '' }), APP_LINK, 'no https form: the app link');
  assert.ok(isOneLine(APP_LINK));
  assert.ok(isOneLine(WEB_LINK));
  assert.equal(isOneLine(APP_LINK + '\n'), false);
  assert.equal(isOneLine(APP_LINK + ' '), false);
  assert.equal(isOneLine(''), false);
  // the recipient's app knows the copied link and offers to connect through it
  assert.equal(classifyLink(APP_LINK)?.kind, 'join');
  assert.deepEqual(joinInfo(APP_LINK), { version: 2, hasSecret: false });
  assert.equal(classifyLink(WEB_LINK)?.kind, 'join');

  const card = src('components/ExitAccessCard.svelte');
  assert.match(card, /App\.GetExitLink\(/, 'the copy asks the core for the link');
  assert.match(card, /const value = exitLinkValue\(/, 'the value is the core answer, not rebuilt text');
  assert.match(card, /await copy\(value\)/, 'the value is copied as it is');
  assert.match(card, /setTimeout\([\s\S]{0,40}?2000\)/, 'the icon turns to a check for two seconds');
  assert.match(card, /toast\(\{[\s\S]{0,120}?proxy\.xs\.copied/, 'a toast says the link is copied');
  assert.match(card, /let form = EXIT_FORM_WEB/, 'https is the default form');
});

// Sharing off: the link is not shown and the copy button does nothing, with a hint why.
test('sharing off disables copying and hides the link', () => {
  const card = src('components/ExitAccessCard.svelte');
  assert.match(card, /if \(!enabled\) return;/, 'the copy handler refuses when sharing is off');
  assert.match(card, /\{#if enabled && link\}/, 'the link is not drawn when sharing is off');
  assert.match(card, /disabled=\{!enabled\}/, 'the buttons are disabled when sharing is off');
  assert.match(card, /\$t\('proxy\.xs\.offHint'\)/, 'a hint says why');
  const proxySrc = src('views/Proxy.svelte');
  assert.match(proxySrc, /<ExitAccessCard \{contacts\} access=\{sharing\.access\} enabled=\{sharing\.enabled\}/, 'the card is mounted on protocol 2 too');
  assert.doesNotMatch(proxySrc, /\{#if !v2\}<ExitAccessCard/, 'the sharing card is not v1-only any more');
});

// The share action sends the link to a contact in a personal chat, with the warning; the recipient
// opens it as an exit. Windows' own share is offered only where the system has it.
test('share sends the whole link with the IP warning to a contact', () => {
  const msg = shareMessage(APP_LINK, 'Traffic leaves from your IP address; share only with people you trust.');
  assert.ok(msg.startsWith(APP_LINK), msg);
  assert.match(msg, /IP address/);
  assert.match(msg, /trust/);
  assert.ok(msg.includes(APP_LINK), 'the link travels whole');
  const card = src('components/ExitAccessCard.svelte');
  assert.match(card, /App\.SendMessage\(/, 'it goes into the personal chat');
  assert.match(card, /shareMessage\(/, 'the message carries the link and the warning');
  assert.match(card, /navigator\.share|canSystemShare/, 'the system share is offered where it exists');
  assert.match(card, /proxy\.xs\.shareCopy/, 'otherwise the copy action is there');
  const open = src('components/OpenLink.svelte');
  assert.match(open, /links\.useAsExit/, 'the recipient has the connect action');
  assert.match(open, /App\.StartVPNVia\(link\.text\)/, 'the action starts the VPN through the link');
});

// M2: the chat gets the https form even when the card shows the app form, and the recipient's
// client makes it clickable and opens the same exit link.
test('share sends the https form and the recipient can open it', () => {
  assert.equal(shareLinkValue(INFO, EXIT_FORM_APP), WEB_LINK, 'a custom scheme does not go to a chat');
  const text = shareMessage(shareLinkValue(INFO, EXIT_FORM_APP), 'Traffic leaves from your IP address.');
  const hit = linkify(text).find((p) => p.href);
  assert.ok(hit, 'the shared link is clickable in the chat');
  assert.equal(fromWebLink(hit.href), APP_LINK);
  assert.equal(classifyLink(hit.href)?.kind, 'join');
  assert.deepEqual(joinInfo(hit.href), { version: 2, hasSecret: false });
  const card = src('components/ExitAccessCard.svelte');
  const send = card.slice(card.indexOf('async function sendToContact'), card.indexOf('async function shareSystem'));
  assert.match(send, /shareLinkValue\(info, form\)/, 'the chat gets the share form, not the display form');
});

// Revoking issues a new link: the card asks the core, which closes the window and reissues the card.
test('revoking issues a new link', () => {
  const card = src('components/ExitAccessCard.svelte');
  assert.match(card, /App\.SharingNewLink\(/, 'the revoke asks for a new link');
  assert.match(card, /proxy\.xs\.revoke/, 'the action is offered');
  assert.match(card, /proxy\.xs\.until/, 'the end of the open access is shown');
  assert.match(card, /App\.SharingOpenFor\(/, 'anyone with the link is opened for a time');
  assert.match(card, /App\.SharingCloseOpen\(/, 'and can be closed');
});

// The QR code is shown in a window and saved as a PNG.
test('the QR code opens in a window and saves as PNG', () => {
  assert.equal(QR_FILE, 'echofog-exit.png');
  const card = src('components/ExitAccessCard.svelte');
  assert.match(card, /QRCode\.toDataURL/, 'the QR is drawn');
  assert.match(card, /showQR|qrOpen/, 'in a window');
  assert.match(card, /App\.SaveExitQR\(/, 'the PNG is saved through the core dialog');
  assert.match(card, /QR_FILE/, 'with its file name');
  assert.match(card, /form === EXIT_FORM_WEB \? 'proxy\.xs\.qrHint' : 'proxy\.xs\.qrHintApp'/, 'the QR hint matches the chosen form');
  assert.ok(proxy.en['proxy.xs.qrHintApp'] && proxy.ru['proxy.xs.qrHintApp'], 'the app-form hint exists in both languages');
});

// The texts are neutral in Russian and name the IP and the trust in both languages.
test('the exit share texts exist in both languages and warn about the IP', () => {
  const en = proxy.en;
  const ru = proxy.ru;
  const keys = Object.keys(en).filter((k) => k.startsWith('proxy.xs.'));
  assert.ok(keys.length >= 15, 'the share card has its texts: ' + keys.length);
  for (const k of keys) {
    assert.ok(ru[k], 'ru ' + k);
    assert.equal((ru[k].match(/\{[a-z]+\}/g) || []).sort().join(','), (en[k].match(/\{[a-z]+\}/g) || []).sort().join(','), k);
  }
  assert.match(en['proxy.xs.shareWarn'], /IP address/);
  assert.match(ru['proxy.xs.shareWarn'], /IP-адрес/);
  assert.match(en['proxy.xs.shareWarn'], /trust/i);
  assert.match(ru['proxy.xs.shareWarn'], /довер/i);
  const bad = /(?:^|[\s.,:;(])(?:подключитесь|отключите|включите|нажмите|выберите|введите|откройте|закройте|подтвердите|отклоните|убедитесь)(?=[\s.,:;)!?]|$)/i;
  for (const k of Object.keys(ru).filter((x) => x.startsWith('proxy.xs.'))) assert.doesNotMatch(ru[k], bad, k);
});

// The share card writes nothing to the app log: a link, an address or an ID would end up in a report.
test('the share card logs no links, addresses or IDs', () => {
  const card = src('components/ExitAccessCard.svelte');
  assert.doesNotMatch(card, /LogUI|uilog|log\.(?:debug|info|warn|error)\(/, 'no log calls in the share card');
});
