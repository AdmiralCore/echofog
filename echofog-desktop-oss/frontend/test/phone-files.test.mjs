import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { NOT_ON_PHONE, NAMES_NOT_ON_PHONE, NAMES_ANSWERED_BY_HOST } from '../src/lib/platform.js';
import { withdrawn } from '../src/lib/filefail.js';
import { installShim } from '../src/lib/android/bridge.js';

// E19-PHONE-FILES-1a: the paper clip and the card of a file are open on the phone.

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
const listed = () => Object.values(NAMES_NOT_ON_PHONE).join(' ').split(/\s+/);

test('sending and taking files is offered on the phone, keeping them is not yet', () => {
  assert.ok(!NOT_ON_PHONE.includes('files'));
  assert.ok(NOT_ON_PHONE.includes('fileStore'));
  assert.doesNotMatch(src('features/chat/Composer.svelte'), /offers\('files'\)/);
});

test('the table of the names the phone lacks follows', () => {
  for (const name of ['AcceptFile', 'CancelFile', 'DeclineFile', 'IsRiskyFile', 'ListFileTransfers']) {
    assert.ok(!listed().includes(name), `${name} is on the phone now`);
  }
  const table = src('platform.js').split('NAMES_NOT_ON_PHONE = split({')[1].replace(/^\s*\/\/.*\r?\n/gm, '');
  const group = (key) => table.match(new RegExp(`\\n  ${key}:\\s*((?:'[^']*'\\s*\\+?\\s*)+)`))[1];
  assert.match(group('fileStore'), /\bPinFile\b/);
  // E19-PHONE-FILES-1b: choosing and keeping are the host's own dialogs now; opening in another program is not there
  assert.ok(group('host').includes('OpenTransferFile'));
  for (const name of ['PickAndSendFile', 'PickAndSendGroupFile', 'ShowTransferFile']) {
    assert.ok(!group('host').includes(name), `${name} is answered by the host`);
    assert.ok(NAMES_ANSWERED_BY_HOST.includes(name), name);
  }
  // PHONE-SAVED-ALBUM-1: the files of an album are chosen, sent and the text of a message kept by the host too
  for (const name of ['PickFiles', 'SendPickedAlbum', 'SendPickedFile', 'SendPickedGroupFile', 'SaveTextFile']) {
    assert.ok(!Object.values(NAMES_NOT_ON_PHONE).flat().includes(name), `${name} is answered by the host`);
    assert.ok(NAMES_ANSWERED_BY_HOST.includes(name), name);
  }
  assert.ok(group('desktop').includes('OfferDroppedFiles'), 'nothing is dropped on a phone');
});

test('the sender is told when this device no longer serves a file of a space', () => {
  const shared = { group: 'g', state: 'failed', error: 'expired: nobody took the file' };
  assert.equal(withdrawn(shared, true), true);
  assert.equal(withdrawn({ group: 'g', state: 'cancelled', cleared: true }, true), true);
  assert.equal(withdrawn(shared, false), false);
  assert.equal(withdrawn({ state: 'done', cleared: true }, true), false);
  assert.equal(withdrawn({ group: 'g', state: 'offered' }, true), false);
  assert.equal(withdrawn(undefined, true), false);
  const card = src('components/FileCard.svelte');
  assert.match(card, /withdrawn\(xfer, mine\)/);
  assert.match(card, /files\.st\.withdrawn/);
  const texts = src('i18n/ns/files.js');
  assert.match(texts, /'files\.st\.withdrawn': 'файл больше не раздаётся с этого устройства'/);
  assert.equal(texts.match(/'files\.st\.withdrawn':/g).length, 2);
  assert.equal(texts.match(/'files\.saveAs':/g).length, 2);
});

test('the card on the phone offers to save a file, and no keeping', () => {
  const card = src('components/FileCard.svelte');
  assert.match(card, /onPhone\(\) \? 'files\.saveAs' : 'files\.showInFolder'/);
  assert.match(card, /offers\('fileStore'\)\}\s*<button[^>]*aria-pressed=\{!!xfer\.pinned\}/);
});

// the phone says which transfer changed and nothing else; the screens expect the transfer itself
function shim() {
  let deliver = () => {};
  const calls = [];
  let release;
  let list = [{ id: 'a', state: 'active', done: 1 }, { id: 'b', state: 'offered' }, { id: 'c', state: 'done' }];
  const win = {
    __efbridge: {
      call(name) {
        calls.push(name);
        const answer = JSON.stringify(list);
        return new Promise((ok) => { release = () => ok(answer); });
      },
      onEvent(fn) { deliver = fn; },
      openURL() {},
    },
  };
  installShim(win, { unavailable: () => '' });
  const got = [];
  win.runtime.EventsOnMultiple('file:transfer', (t) => got.push(t), -1);
  const news = (id) => deliver(JSON.stringify({ event: 'file:transfer', data: { id } }));
  const tick = () => new Promise((r) => setImmediate(r));
  return { calls, got, news, tick, answer: async () => { release(); await tick(); await tick(); }, deliver: (j) => deliver(j) };
}

test('a changed transfer is read by call, and many signals make few reads', async () => {
  const s = shim();
  s.news('a');
  await s.tick();
  s.news('b');
  s.news('b');
  s.news('a');
  await s.tick();
  assert.deepEqual(s.calls, ['ListFileTransfers']);
  await s.answer();
  assert.deepEqual(s.got.map((t) => t.id), ['a']);
  assert.equal(s.got[0].state, 'active');
  assert.deepEqual(s.calls, ['ListFileTransfers', 'ListFileTransfers']);
  await s.answer();
  assert.deepEqual(s.got.map((t) => t.id), ['a', 'a', 'b']);
  assert.equal(s.calls.length, 2);
});

test('after lost events every transfer is read again', async () => {
  const s = shim();
  s.deliver(JSON.stringify({ event: 'efbridge:resync', data: {} }));
  await s.tick();
  await s.tick();
  assert.ok(s.calls.includes('ListFileTransfers'), s.calls.join(' '));
  await s.answer();
  assert.deepEqual(s.got.map((t) => t.id), ['a', 'b', 'c']);
});

test('on the phone the paper clip asks the host for several files, as the computer does', () => {
  assert.match(src('stores/files.js'), /if \(!get\(isV2\)\) \{/);
  assert.doesNotMatch(src('stores/files.js'), /onPhone/);
});
