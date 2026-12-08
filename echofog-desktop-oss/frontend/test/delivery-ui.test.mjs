import { chatsSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { deliveryView, nextState, presenceView } from '../src/lib/delivery.js';
import { addMissed, seen, unseen, withMissed } from '../src/lib/missed.js';
import ns from '../src/lib/i18n/ns/chats.js';

const text = (lang, v) => ns[lang][v.key].replace(/\{(\w+)\}/g, (_, k) => (v.params && v.params[k] && v.params[k].startsWith('chats.') ? ns[lang][v.params[k]] : v.params?.[k]));

test('every state of an own message has its mark and its text', () => {
  const want = { offline: ['clock', 'В очереди'], relayed: ['check', 'На сервере'], delivered: ['checks', 'Доставлено'] };
  for (const [state, [icon, ru]] of Object.entries(want)) {
    const v = deliveryView(state);
    assert.equal(v.icon, icon, state);
    assert.equal(text('ru', v), ru, state);
    assert.ok(ns.en[v.key], state);
  }
  const stale = deliveryView('stale');
  assert.equal(stale.icon, 'alert');
  assert.equal(text('ru', stale), 'Адрес собеседника устарел. Попросите новую ссылку или напишите через общее пространство');
  const failed = deliveryView('expired', 'the recipient refused it');
  assert.equal(failed.error, true);
  assert.equal(text('ru', failed), 'Ошибка: собеседник не принимает письмо');
  assert.equal(text('ru', deliveryView('expired', 'something new')), 'Ошибка: доставить не удалось');
});

test('a stale message goes on to the relay again; what arrived stays', () => {
  assert.equal(nextState('relayed', 'stale'), 'stale');
  assert.equal(nextState('stale', 'relayed'), 'relayed');
  assert.equal(nextState('stale', 'delivered'), 'delivered');
  assert.equal(nextState('delivered', 'stale'), 'delivered');
  assert.equal(nextState('relayed', 'offline'), 'relayed');
});

test('the three things said about a contact, and nothing about anybody who is not a mutual one', () => {
  const now = 1_800_000_000_000;
  const dm = { kind: 'direct', online: false, lastSeen: 0 };
  assert.deepEqual(presenceView({ ...dm, online: true }, now), { on: true, key: 'chats.presence.online', params: {} });
  assert.deepEqual(presenceView({ ...dm, lastSeen: now - 90_000 }, now), { on: true, key: 'chats.presence.online', params: {} });
  assert.deepEqual(presenceView({ ...dm, lastSeen: now - 5 * 60_000 }, now), { on: false, key: 'chats.presence.seen', params: { n: 5 } });
  assert.deepEqual(presenceView({ ...dm, online: true, presenceHidden: true }, now), { on: false, key: 'chats.presence.hidden', params: {} });
  for (const c of [{ ...dm, online: true, request: true }, { ...dm, online: true, asks: true }, { ...dm, online: true, blocked: true }, { ...dm, kind: 'group', online: true }]) {
    assert.equal(presenceView(c, now), null);
  }
  for (const k of ['online', 'seen', 'hidden']) assert.ok(ns.ru['chats.presence.' + k] && ns.en['chats.presence.' + k], k);
});

test('a missed call is one line in its chat and counts until the chat is opened', () => {
  let book = addMissed({}, { from: 'p1', callId: 'c1', timestamp: 2000 });
  book = addMissed(book, { from: 'p1', callId: 'c1', timestamp: 3000 });
  assert.equal(unseen(book, 'p1'), 1);
  assert.equal(unseen(book, 'p2'), 0);
  const feed = withMissed([{ id: 'a', ts: 1000 }, { id: 'b', ts: 4000 }], book, 'p1', 'Пропущенный звонок');
  assert.deepEqual(feed.map((m) => m.id), ['a', 'missed:c1', 'b']);
  assert.equal(feed[1].system, true);
  assert.equal(feed[1].text, 'Пропущенный звонок');
  book = seen(book, 'p1');
  assert.equal(unseen(book, 'p1'), 0);
  assert.equal(withMissed([], book, 'p1', 'x').length, 1, 'the line stays');
});

test('the window is wired to them', () => {
  const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
  assert.match(read('features/chat/MessageBubble.svelte'), /deliveryView\(/);
  assert.match(read('features/chat/ChatHeader.svelte'), /presenceView\(/);
  assert.match(read('features/chat/ContactProfile.svelte'), /presenceView\(/);
  assert.match(read('features/chat/ChatInfo.svelte'), /presenceView\(/);
  assert.match(read('features/chat/MessageList.svelte'), /withMissed\(/);
  const chats = chatsSource();
  assert.match(chats, /addMissed\(/);
  assert.match(chats, /call:missed[\s\S]{0,600}declineIncomingCall\(\)/, 'a call that was taken back stops ringing');
});

test('a message whose letter waits for the address of the recipient says so', () => {
  const v = deliveryView('awaiting');
  assert.equal(v.icon, 'clock');
  assert.equal(text('ru', v), 'Ожидает адресата');
  assert.ok(ns.en[v.key] && ns.en[v.note] && ns.ru[v.note]);
  assert.equal(nextState('offline', 'awaiting'), 'awaiting');
  assert.equal(nextState('awaiting', 'offline'), 'offline');
  assert.equal(nextState('awaiting', 'relayed'), 'relayed');
  assert.equal(nextState('relayed', 'awaiting'), 'relayed');
  assert.equal(nextState('delivered', 'awaiting'), 'delivered');
});

test('a mailbox that takes nothing is told as such, not as an old address', () => {
  const full = deliveryView('stale', 'the mailbox of the recipient is unavailable');
  assert.equal(full.icon, 'alert');
  assert.equal(ns.ru[full.key], 'Не доставлено: ящик получателя недоступен. Отправка повторится сама');
  assert.equal(ns.en[full.key], "Not delivered: the recipient's mailbox is unavailable. It will be sent again by itself");
});

test('a letter that waits says why, in our words', () => {
  const cases = {
    'chat: no forwarding relay': 'Нет релея — ждём подключения',
    'node: relay-required': 'Нужен релей — ждём подключения',
    'chat: relay unreachable': 'Релей не отвечает — повторим сами',
    'the recipient was not found': 'Получатель пока не найден — ждём его адрес',
    'no mailbox address of the recipient': 'Адрес ящика получателя ещё не известен',
    'chat: the key of the mailbox relay is not known': 'Адрес ящика получателя ещё не известен',
    'no-own-device-card': 'Ждём данные другого своего устройства',
    'session: peer device is removed from its account': 'Устройство отключено от аккаунта',
    'single-hop-mail': 'Письмо идёт через один сервер: второго пока нет',
    'mailbox-paused': 'Ящик получателя просит подождать — повторим позже',
    'entry-needs-consent': 'Нужно согласие на узел входа',
  };
  for (const [why, ru] of Object.entries(cases)) {
    const v = deliveryView('offline', why);
    assert.equal(ns.ru[v.note], ru, why);
    assert.ok(ns.en[v.note], why);
    assert.equal(ns.ru[v.key], 'В очереди', why);
    assert.equal(v.action, why === 'entry-needs-consent' ? 'entry' : undefined, why);
  }
  assert.equal(deliveryView('offline', 'something new').note, 'chats.dlv.queued');
  assert.equal(deliveryView('relayed', 'chat: no forwarding relay').note, 'chats.dlv.server');
});

test('the window shows the reason of the list and offers the entry node', () => {
  const read = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
  assert.match(chatsSource(), /reason: reasons\.get\(m\.id\) \|\| m\.reason \|\| ''/);
  const bubble = read('features/chat/MessageBubble.svelte');
  assert.match(bubble, /dlv\.action === 'entry'/);
  assert.match(bubble, /focus\.set\('bootstrap'\)/);
  assert.ok(ns.ru['chats.wait.entryButton'] && ns.en['chats.wait.entryButton']);
});
