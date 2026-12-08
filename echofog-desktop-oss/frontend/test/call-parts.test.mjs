import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync } from 'node:fs';
import { moduleOf } from './hide-stubs.mjs';

// The call service is made of the parts in services/call-*.js. A part left out of mix() would be missed only when
// the person reaches its button.

globalThis.localStorage = { length: 0, key: () => null, getItem: () => null, setItem: () => {}, removeItem: () => {} };
globalThis.window = {};
globalThis.__stub = (spec) => moduleOf(spec, spec === '../pace-loop.js' ? { createPace: () => ({}) } : {});

const { callService } = await import('../src/lib/services/call.service.js?stubbed');

const services = new URL('../src/lib/services/', import.meta.url);

test('every part of the call service is on the service', async () => {
  const parts = [];
  for (const file of readdirSync(services).filter((f) => /^call-\w+\.js$/.test(f))) {
    const exported = Object.values(await import(new URL(file + '?stubbed', services)));
    // a class of the service's methods; CallEnded, an Error, is not one
    parts.push(...exported.filter((x) => /^class /.test(String(x)) && !(x.prototype instanceof Error)));
  }
  assert.ok(parts.length >= 9, 'the parts were found: ' + parts.length);
  for (const part of parts) {
    for (const name of Object.getOwnPropertyNames(part.prototype).filter((n) => n !== 'constructor')) {
      assert.equal(callService[name], part.prototype[name], `${part.name}.${name} is not on the service`);
    }
  }
});
