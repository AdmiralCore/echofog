import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { checkName, skeleton, searchQuery, claimOutcome, retryLater, canRegister, markLine, searchNote, MAX_FOUND } from '../src/lib/names.js';
import texts from '../src/lib/i18n/ns/names.js';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

// names.md section 2
test('a name is 3 to 32 of a-z, 0-9 and _, starting with a letter', () => {
  assert.deepEqual(checkName('Alice_01'), { name: 'alice_01', error: '' });
  assert.deepEqual(checkName('  @Bob '), { name: 'bob', error: '' });
  assert.equal(checkName('ab').error, 'short');
  assert.equal(checkName('a'.repeat(33)).error, 'long');
  assert.equal(checkName('аlice').error, 'chars'); // a Cyrillic letter is not translated
  assert.equal(checkName('al ice').error, 'chars');
  assert.equal(checkName('1alice').error, 'start');
  assert.equal(checkName('_alice').error, 'start');
  assert.equal(checkName('alice_').error, 'end');
  assert.equal(checkName('al__ice').error, 'double');
  assert.equal(checkName('').error, 'empty');
});

test('reserved names are refused by their skeleton', () => {
  assert.equal(skeleton('adm1n'), skeleton('admln'));
  assert.equal(skeleton('r_n'), 'm');
  assert.equal(checkName('adm1n').error, 'reserved');
  assert.equal(checkName('echo_fog_help').error, 'reserved');
  assert.equal(checkName('administrators').error, '');
});

// names.md sections 5 and 9
test('an exact @name is looked up, three letters or more are searched', () => {
  assert.deepEqual(searchQuery('@Alice'), { kind: 'exact', text: 'alice' });
  assert.deepEqual(searchQuery('ali'), { kind: 'prefix', text: 'ali' });
  assert.equal(searchQuery('al').kind, 'short');
  assert.equal(searchQuery('@al').kind, 'short');
  assert.equal(searchQuery('кто').kind, 'bad');
  assert.equal(searchQuery('  ').kind, 'short');
  assert.equal(MAX_FOUND, 20);
});

// A refusal says what happened; a busy or silent server says nothing about the name.
test('every answer of a claim has its words', () => {
  for (const status of ['taken', 'reserved', 'bad-name', 'too-soon', 'puzzle', 'rate', 'stale', 'invalid', 'queued', 'unavailable', 'no-relay', 'too-hard']) {
    const { key } = claimOutcome({ status });
    for (const l of ['en', 'ru']) assert.ok(texts[l][key], `${l} ${key}`);
  }
  assert.equal(claimOutcome({ status: 'ok' }).key, '');
  assert.equal(claimOutcome({ status: 'unavailable' }).waits, true);
  assert.equal(claimOutcome({ status: 'queued' }).waits, true);
  assert.equal(claimOutcome({ status: 'taken' }).waits, false);
  assert.equal(claimOutcome({ status: 'something new' }).key, 'names.err.other');
  assert.equal(retryLater('rate'), true);
  assert.equal(retryLater('not-found'), false);
});

// names.md section 3: search by name is for hidden nodes only; the core refuses and writes nothing
test('a node with a listener is told why it cannot be found by name', () => {
  const o = claimOutcome({ status: 'names-needs-hidden' });
  assert.deepEqual(o, { key: 'names.err.names-needs-hidden', waits: false });
  assert.equal(texts.ru[o.key], 'Поиск по имени работает в скрытом режиме: иначе по имени можно узнать адрес устройства');
  assert.equal(texts.en[o.key], "Search by name works in hidden mode: otherwise a device's address could be learnt from its name");
  // the box shows what the core holds, not the click it refused
  assert.match(read('../src/lib/components/NamesCard.svelte'), /box\.checked = !!\$names\.findable/);
});

// names.md section 5: a search says whether the server is busy or silent; nothing is sent again by itself
test('a search has its own words, none of them those of a registration', () => {
  assert.equal(searchNote('rate'), 'names.search.busy');
  assert.equal(searchNote('unavailable'), 'names.search.unavailable');
  for (const status of ['puzzle', 'queued', 'something new', undefined]) assert.equal(searchNote(status), 'names.search.failed', String(status));
  for (const key of ['names.search.busy', 'names.search.unavailable', 'names.search.failed', 'names.search.after']) {
    for (const l of ['en', 'ru']) assert.ok(texts[l][key], `${l} ${key}`);
  }
  assert.match(texts.ru['names.search.busy'], /\{time\}/);
});

// An error of a search or of an addition is never shown as "nothing found"
test('only not-found says that nobody was found', () => {
  assert.equal(searchNote('ok'), '');
  assert.equal(searchNote('not-found'), 'names.search.none');
  for (const status of ['rate', 'stale', 'invalid', 'puzzle', 'unavailable', 'no-relay', 'too-hard', 'something new', undefined]) {
    const key = searchNote(status);
    assert.notEqual(key, 'names.search.none', String(status));
    for (const l of ['en', 'ru']) assert.ok(texts[l][key], `${l} ${key}`);
  }
});

test('a new key under a known name is added only after a yes', () => {
  const src = read('../src/lib/components/NameSearch.svelte');
  assert.match(src, /'key-changed'/);
  assert.match(src, /NamesAdd\(name, consent, newKey\)/);
  assert.match(src, /names\.movedAdd/);
});

test('registration needs a good name and an explicit choice of being found', () => {
  assert.equal(canRegister('alice', null), false);
  assert.equal(canRegister('alice', false), true);
  assert.equal(canRegister('alice', true), true);
  assert.equal(canRegister('al', true), false);
});

test('the mark of a confirmed name goes when the name moved, not when it could not be checked', () => {
  assert.equal(markLine({ name: 'alice', checked: 1_800_000_000 }).key, 'names.card.confirmed');
  assert.equal(markLine({ name: 'alice', checked: 1_800_000_000, moved: true }).key, 'names.card.moved');
  assert.equal(markLine({ name: '' }), null);
  assert.equal(markLine(null), null);
  assert.equal(markLine({ name: 'alice', checked: 0 }), null);
});

test('the texts are the same set in both languages and follow the specification', () => {
  assert.deepEqual(Object.keys(texts.en).sort(), Object.keys(texts.ru).sort());
  assert.equal(texts.ru['names.findable'], 'Меня можно найти по имени');
  assert.equal(texts.en['names.findable'], 'People can find me by name');
  assert.equal(texts.ru['names.card.check'], 'Проверить имя');
  assert.equal(texts.ru['names.card.weekly'], 'Проверять имена контактов раз в неделю');
  assert.equal(texts.ru['names.movedTitle'], 'Ключ под этим именем сменился');
  assert.equal(texts.en['names.movedKept'], 'The contact and the chat stay on the old key.');
});

test('the screens are in the window', () => {
  assert.match(read('../src/lib/views/Settings.svelte'), /<NamesCard \/>/);
  assert.match(read('../src/lib/views/Chats.svelte'), /<NameSearch /);
  assert.match(read('../src/lib/features/chat/ContactProfile.svelte'), /<ContactName /);
  const card = read('../src/lib/components/NamesCard.svelte');
  assert.equal((card.match(/type="radio"/g) || []).length, 2);
  assert.match(card, /names\.told/);
  // requests go out when the person confirms, not on each key
  assert.doesNotMatch(read('../src/lib/components/NameSearch.svelte'), /on:input=\{(search|find)/);
});
