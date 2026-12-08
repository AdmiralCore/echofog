import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// ANDROID-APP-2: "stay connected" has a switch in the settings, on Android only.
const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('the settings have the Android connection card, and the desktop does not offer it in a search', () => {
  const settings = src('views/Settings.svelte');
  assert.match(settings, /import AndroidConnectionCard from '\.\.\/components\/AndroidConnectionCard\.svelte'/);
  assert.match(settings, /id: 'connection', g: 'app', kw: \['android\.connTitle', 'android\.connHint'\], android: true/);
  assert.match(settings, /shown\('connection'\)/);
  assert.match(settings, /!\(x\.android && !onAndroid\)/);
});

test('the card is empty without the Android host and takes the answer of the host', () => {
  const card = src('components/AndroidConnectionCard.svelte');
  assert.match(card, /window\.__efandroid/);
  assert.match(card, /\{#if host\}/);
  assert.match(card, /on = await host\.setConnection\(/);
});

test('the texts of the card exist in English and in Russian, in the words of the consent', async () => {
  const ns = (await import('../src/lib/i18n/ns/android.js')).default;
  for (const l of ['en', 'ru']) for (const k of ['android.connTitle', 'android.connHint']) assert.ok(ns[l][k], `${l} ${k}`);
  assert.equal(ns.ru['android.connTitle'], 'Держать связь');
  assert.match(ns.ru['android.connHint'], /постоянное уведомление.*расход батареи/i);
});
