// The screens of user names, mounted: what they do, not what their source says.
import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { installDom, fakeClock, mount, unmountAll, byTag, flush } from './ui-harness.mjs';
import { moduleOf } from './hide-stubs.mjs';
import * as rules from '../src/lib/names.js';

installDom();
fakeClock();
const { writable } = await import('./svelte-store-stub.mjs');

const calls = [];
const asked = [];
let backend = {};
let answer = false; // what the person says to a question
const App = new Proxy({}, { get: (_, k) => async (...a) => { calls.push([k, ...a]); return backend[k]?.(...a); } });
const names = writable({ available: true });
globalThis.__stub = (spec) => moduleOf(spec, {
  '../api.js': { App, errText: (e) => e.message },
  '../i18n/index.js': { t: writable((k) => k), lang: writable('ru'), intlLocale: () => 'ru-RU' },
  '../stores/dialog.js': { ask: async (q) => { asked.push(q.title); return answer; } },
  '../stores/names.js': { names, refreshNames: async () => {} },
  '../names.js': rules,
}[spec] || {});

const settle = async () => { for (let i = 0; i < 40; i++) await Promise.resolve(); flush(); };
const text = (n) => (n.nodeType === 3 ? n.data : n.childNodes.map(text).join(''));
const fire = (el, ev, value) => { if (value !== undefined) el.value = value; for (const f of el.handlers[ev] || []) f.call(el, { preventDefault() {}, currentTarget: el, target: el }); flush(); };
const load = async (name, props) => {
  const { default: C } = await import(`../src/lib/components/${name}.svelte`);
  const m = mount(C, props);
  await settle();
  return m.target;
};
afterEach(() => { unmountAll(); calls.length = 0; asked.length = 0; backend = {}; answer = false; });

test('registration preselects nothing about being found', async () => {
  const card = await load('NamesCard');
  const radios = byTag(card, 'input').filter((i) => i.__value === true || i.__value === false);
  assert.equal(radios.length, 2);
  assert.deepEqual(radios.map((r) => !!r.checked), [false, false]);
});

const search = async (typed) => {
  const form = await load('NameSearch');
  fire(byTag(form, 'input')[0], 'input', typed);
  fire(byTag(form, 'form')[0] || form.childNodes.find((n) => n.tagName === 'FORM'), 'submit');
  await settle();
  return form;
};
const adds = () => calls.filter((c) => c[0] === 'NamesAdd').map((c) => c.slice(1));

for (const [status, flags] of [['key-changed', ['bob', false, true]], ['entry-needs-consent', ['bob', true, false]]]) {
  test(`${status}: a no adds nothing, a yes asks the core again`, async () => {
    backend = { NamesAdd: (_n, consent, newKey) => (consent || newKey ? { status: 'ok' } : { status }) };
    await search('@bob');
    assert.equal(asked.length, 1);
    assert.deepEqual(adds(), [['bob', false, false]]);
    unmountAll(); calls.length = 0; answer = true;
    await search('@bob');
    assert.deepEqual(adds(), [['bob', false, false], flags]);
  });
}

test('a silent name server is said in the words of a search', async () => {
  backend = { NamesSearch: () => ({ status: 'unavailable' }) };
  const form = await search('bob');
  assert.match(text(form), /names\.search\.unavailable/);
  assert.doesNotMatch(text(form), /names\.err\./);
});

test('a check that was not made leaves the name as it was', async () => {
  backend = { NamesOfContact: () => ({ name: 'bob', checked: 1 }), NamesCheckContact: () => ({ status: 'invalid' }) };
  const card = await load('ContactName', { peerId: 'aa' });
  fire(byTag(card, 'button')[0], 'click');
  await settle();
  assert.match(text(card), /@bob[\s\S]*names\.card\.noAnswer/);
});
