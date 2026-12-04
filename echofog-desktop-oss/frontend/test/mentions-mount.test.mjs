import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { installDom, fakeClock, mount, unmountAll, all, byTag, flush } from './ui-harness.mjs';
import { moduleOf } from './hide-stubs.mjs';

// The field of a message on a fake DOM: "@" offers the people, the keys of the list, what is written and sent.

installDom();
// what svelte's dispatch asks of the document
document.createEvent = () => ({ initCustomEvent(type, _b, _c, detail) { this.type = type; this.detail = detail; } });
fakeClock();

const { writable } = await import('./svelte-store-stub.mjs');
const mentions = await import('../src/lib/mentions.js');
const id = (c) => c.repeat(64);
const people = writable({
  'g:1': [{ id: id('a'), show: 'Анна', label: 'Анна' }, { id: id('b'), show: 'Борис', label: 'Борис' }],
});
const picks = new Map();
const pickedFor = (k) => (picks.has(k) ? picks : picks.set(k, new Map())).get(k);
const stubs = {
  '../../mentions.js': mentions,
  '../../stores/mentionPeople.js': { mentionPeople: people, pickedFor, loadPeople: () => {} },
  '../../stores/protocol.js': { isV2: writable(true) },
  './context.js': { useChat: () => ({ nameOf: writable(() => '') }) },
  '../../i18n/index.js': { t: writable((k) => k), tr: (k) => k },
  '../../motion.js': { reduced: writable(true), wow: writable(false), DUR: () => 0 },
  '../../tones.js': { TONES: [], outgoing: (text) => ({ text, tone: '' }), toneMetadata: () => '', withTone: (m) => m, drawingCaption: (text) => ({ caption: text, tone: '' }) },
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});

const { default: Composer } = await import('../src/lib/features/chat/Composer.svelte');
const settle = async () => { for (let i = 0; i < 8; i++) await Promise.resolve(); flush(); };

afterEach(() => { unmountAll(); picks.clear(); });

function open(conv = { id: 'g:1', kind: 'group', groupId: '1', can: {} }) {
  const view = mount(Composer, { conv });
  const area = byTag(view.target, 'textarea')[0];
  area.focus = () => {};
  area.setSelectionRange = (a) => { area.selectionStart = a; };
  const fire = (name, e = {}) => { for (const f of [...(area.handlers[name] || [])]) f.call(area, { currentTarget: area, target: area, preventDefault() {}, stopPropagation() {}, ...e }); flush(); };
  const type = async (text) => { area.value = text; area.selectionStart = text.length; fire('focus'); fire('input'); await settle(); };
  const key = async (k) => { let taken = false; fire('keydown', { key: k, preventDefault() { taken = true; } }); await settle(); return taken; };
  const rows = () => all(view.target, (e) => e.attrs.role === 'option');
  return { view, area, type, key, rows, fire };
}

test('"@" and letters offer the people; arrows and Enter write the mention; it goes beside the text', async () => {
  const { view, area, type, key, rows } = open();
  const sent = [];
  view.component.$on('submit', (e) => sent.push(e.detail));
  // the field is bound both ways: what is picked comes back to the element
  await type('привет @');
  assert.equal(rows().length, 2);
  await type('привет @бо');
  assert.equal(rows().length, 1);
  await type('привет @');
  assert.ok(await key('ArrowDown'));
  assert.ok(await key('Enter'), 'Enter picks, it does not send');
  assert.equal(area.value, 'привет @Борис ');
  assert.equal(rows().length, 0);
  assert.equal(sent.length, 0);
  await key('Enter');
  assert.deepEqual(sent, [{ text: 'привет @Борис ', metadata: '', mentions: [id('b')], mentionAll: false }]);
});

test('Tab picks too, Esc closes the list and leaves the text', async () => {
  const { area, type, key, rows } = open();
  await type('@');
  assert.ok(await key('Escape'));
  assert.equal(rows().length, 0);
  assert.equal(area.value, '@');
  await type('@А');
  assert.equal(rows().length, 0, 'the closed one stays closed while it is typed on');
  await type('да @А');
  assert.equal(rows().length, 1, 'a new "@" opens it again');
  assert.ok(await key('Tab'));
  assert.equal(area.value, 'да @Анна ');
});

test('"@all" is offered only where the core gives the right', async () => {
  const without = open();
  await without.type('@al');
  assert.equal(without.rows().length, 0);
  unmountAll();
  const owner = open({ id: 'g:1', kind: 'group', groupId: '1', can: { mentionAll: true } });
  await owner.type('@al');
  assert.equal(owner.rows().length, 1);
});
