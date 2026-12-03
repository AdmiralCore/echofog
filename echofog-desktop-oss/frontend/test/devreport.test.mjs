import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import logs from '../src/lib/i18n/ns/logs.js';

const src = (p) => { const u = new URL('../' + p, import.meta.url); return existsSync(u) ? readFileSync(u, 'utf8') : ''; };

test('the buttons open the log folder, build the report and show where it is', () => {
  const c = src('src/lib/components/DevReport.svelte');
  assert.match(c, /App\.OpenLogFolder\(\)/);
  assert.match(c, /App\.BuildDevReport\(\)/);
  assert.match(c, /App\.ShowDevReport\(\)/);
  assert.match(c, /logs\.devSaved/);
});

test('they are in Settings > Logs, on the crash report and on the error screen', () => {
  for (const f of ['src/lib/views/Logs.svelte', 'src/lib/components/CrashDialog.svelte', 'src/lib/components/ErrorScreen.svelte']) {
    assert.match(src(f), /<DevReport\s*\/>/, f);
  }
});

test('the bindings and the mock know the new calls, the words are in both languages', () => {
  for (const name of ['OpenLogFolder', 'BuildDevReport', 'ShowDevReport']) {
    for (const f of ['wailsjs/go/main/App.js', 'wailsjs/go/main/App.d.ts', 'src/lib/dev/mock.js']) assert.ok(src(f).includes(name), f + ' ' + name);
  }
  for (const k of ['logs.openFolder', 'logs.devReport', 'logs.devSaved', 'logs.devShow', 'logs.devNote']) {
    assert.ok(logs.en[k] && logs.ru[k], k);
  }
});
