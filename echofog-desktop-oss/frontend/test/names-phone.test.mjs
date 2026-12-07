import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { NAMES_NOT_ON_PHONE } from '../src/lib/platform.js';

const mobile = new URL('../../../echofog-core-oss/mobile/', import.meta.url);
const phone = new Set(readdirSync(mobile).filter((f) => /^screens.*\.go$/.test(f) && !f.endsWith('_test.go'))
  .flatMap((f) => [...readFileSync(new URL(f, mobile), 'utf8').matchAll(/"([A-Z]\w*)"\s*:/g)].map((m) => m[1])));

test('the phone answers every call of the screens of user names', () => {
  const lacking = new Set(Object.values(NAMES_NOT_ON_PHONE).flat());
  for (const n of ['NamesState', 'NamesClaim', 'NamesSetFindable', 'NamesRelease', 'NamesSearch', 'NamesAdd', 'NamesOfContact', 'NamesCheckContact', 'NamesSetWeekly']) {
    assert.ok(phone.has(n), n + ' is not on the list of the phone');
    assert.ok(!lacking.has(n), n + ' is still written down as lacking');
  }
});
