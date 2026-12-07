import { test } from 'node:test';
import assert from 'node:assert/strict';
import { installDom, mount, byTag, flush } from './ui-harness.mjs';
import { moduleOf } from './hide-stubs.mjs';
import * as labels from '../src/lib/labels.js';

// K9b: the switch "do not show my presence" saves what the person chose.

installDom();
const { writable } = await import('./svelte-store-stub.mjs');
const saved = [];
let kept = false;
const app = {
  GetPrivacy: async () => null,
  GetBlockedPeers: async () => [],
  GetReadReceipts: async () => { throw new Error('no such setting'); },
  AllowContactFromSpaces: async () => { throw new Error('no such setting'); },
  GetHidePresence: async () => kept,
  SetHidePresence: async (on) => { saved.push(on); kept = on; },
};
const stubs = {
  '../api.js': { App: app, errText: String },
  '../i18n/index.js': { t: writable((k) => k), lang: writable('ru') },
  '../labels.js': labels,
  '../stores/protocol.js': { isV2: writable(true) },
  '../platform.js': { onPhone: () => false },
};
globalThis.__stub = (spec) => moduleOf(spec, stubs[spec] || {});
const { default: PrivacyCard } = await import('../src/lib/components/PrivacyCard.svelte');

const settle = async () => { for (let i = 0; i < 20; i++) await Promise.resolve(); flush(); };

test('the presence switch saves the choice as it was made', async () => {
  const { target } = mount(PrivacyCard, {});
  await settle();
  const inputs = byTag(target, 'input');
  assert.equal(inputs.length, 1);
  for (const on of [true, false]) {
    for (const f of inputs[0].handlers.change) f({ currentTarget: { checked: on } });
    await settle();
    assert.equal(kept, on);
  }
  assert.deepEqual(saved, [true, false]);
});
