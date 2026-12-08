import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { NOT_ON_PHONE, NAMES_NOT_ON_PHONE, NAMES_ANSWERED_BY_HOST } from '../src/lib/platform.js';

// E19-PHONE-NARROW-1: a backend name the window calls is either answered by the phone (the list of
// echofog-core-oss/mobile) or written down in lib/platform.js as one the phone lacks. A merged branch that
// brings a new name without either answers "not available on Android yet" in silence: this test is red then.

const srcDir = new URL('../src/', import.meta.url);
const mobileDir = new URL('../../../echofog-core-oss/mobile/', import.meta.url);

function files(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    if (e.isDirectory()) return e.name === 'dev' ? [] : files(new URL(e.name + '/', dir));
    return /\.(js|svelte)$/.test(e.name) ? [new URL(e.name, dir)] : [];
  });
}

/** The names a source calls: App.X, app().X, api.X and named imports of the Wails bindings. */
export function calledNames(source) {
  const code = source.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');
  const names = new Set();
  for (const m of code.matchAll(/\b(?:App|app\(\)|api)\??\.([A-Z]\w*)/g)) names.add(m[1]);
  for (const m of code.matchAll(/import\s*\{([^}]*)\}\s*from\s*'[^']*wailsjs\/go\/main\/App(?:\.js)?'/g)) {
    for (const n of m[1].split(',')) if (n.trim()) names.add(n.trim().split(/\s+as\s+/)[0]);
  }
  return names;
}

function phoneNames() {
  const names = new Set();
  for (const f of readdirSync(mobileDir)) {
    if (!/^(screens.*|calls).go$/.test(f) || f.endsWith('_test.go')) continue;
    for (const m of readFileSync(new URL(f, mobileDir), 'utf8').matchAll(/"([A-Z]\w*)"\s*:/g)) names.add(m[1]);
  }
  return names;
}

const unlisted = (called, phone, lacking) => {
  const known = new Set(Object.values(lacking).flat());
  return [...called].filter((n) => !phone.has(n) && !known.has(n)).sort();
};

test('every backend name the window calls is on the phone or written down as lacking', () => {
  const called = new Set(files(srcDir).flatMap((f) => [...calledNames(readFileSync(f, 'utf8'))]));
  const phone = new Set([...phoneNames(), ...NAMES_ANSWERED_BY_HOST]);
  // the reading itself: without these the comparison would be empty and green
  for (const n of ['ChatSend', 'ListGroupMembers', 'GetBootstrapNodes']) assert.ok(phone.has(n) && called.has(n), n);
  for (const n of ['StartVPN', 'SubmitCallAnswer', 'PickAndSendFile', 'GroupAvatars']) assert.ok(called.has(n), n);
  assert.deepEqual(unlisted(called, phone, NAMES_NOT_ON_PHONE), [],
    'add each to the list of echofog-core-oss/mobile, or to NAMES_NOT_ON_PHONE in lib/platform.js');
});

test('a name with neither is found', () => {
  const called = calledNames("import { NewImported } from '@wailsjs/go/main/App';\nawait App.BrandNew(); app().Other?.(); App.ChatSend();\n// App.InAComment\n");
  assert.deepEqual(unlisted(called, new Set(['ChatSend']), { calls: ['Other'] }), ['BrandNew', 'NewImported']);
});

test('every group of lacking names has a reason the window knows', () => {
  const reasons = new Set([...NOT_ON_PHONE, 'vpn', 'wallet', 'desktop', 'host', 'later']);
  for (const key of Object.keys(NAMES_NOT_ON_PHONE)) assert.ok(reasons.has(key), key);
  const all = Object.values(NAMES_NOT_ON_PHONE).flat();
  assert.equal(new Set(all).size, all.length, 'a name written twice');
});

test('each name the host answers is one the bridge of the host reads', () => {
  const bridge = readFileSync(new URL('../../../echofog-android-oss/app/src/main/java/org/echofog/android/Bridge.java', import.meta.url), 'utf8');
  for (const n of NAMES_ANSWERED_BY_HOST) assert.ok(bridge.includes('"' + n + '"'), n);
  const phone = phoneNames();
  for (const n of NAMES_ANSWERED_BY_HOST) assert.ok(!phone.has(n), n + ' must not be a name of the core: a path would reach it');
});
