import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, existsSync } from 'node:fs';
import { ANDROID_SOUNDS, buildAll } from '../scripts/gen-android-sounds.mjs';

// E19-SOUND-MAP-1: the WAV files of the phone's notification channels come from the same synthesizer as the window's
// sounds, and what is in the repository is what the generator makes.

const RAW = new URL('../../../echofog-android-oss/app/src/main/res/raw/', import.meta.url);
const java = (n) => readFileSync(new URL('../../../echofog-android-oss/app/src/main/java/org/echofog/android/' + n, import.meta.url), 'utf8');

test('the generator makes a file for the message, the mention and the ring, the same bytes every time', () => {
  assert.deepEqual(Object.keys(ANDROID_SOUNDS).sort(), ['ef_mention', 'ef_message', 'ef_ring']);
  const a = buildAll();
  const b = buildAll();
  for (const name of Object.keys(ANDROID_SOUNDS)) {
    assert.ok(a[name].length > 5000, name);
    assert.deepEqual(Buffer.from(a[name]), Buffer.from(b[name]), name);
  }
});

test('the files in the repository are what the generator makes (a changed sound needs a new render)', () => {
  const built = buildAll();
  for (const name of Object.keys(ANDROID_SOUNDS)) {
    const file = new URL(name + '.wav', RAW);
    assert.ok(existsSync(file), name + '.wav is missing');
    assert.deepEqual(readFileSync(file), Buffer.from(built[name]), name);
  }
});

test('the host uses them: a channel for each kind, new ids (a channel keeps its sound once made), a repeating ring with vibration', () => {
  const notice = java('MessageNotice.java');
  assert.match(notice, /"messages_v2"/);
  assert.match(notice, /"mentions_v2"/);
  assert.match(notice, /ef_message/);
  assert.match(notice, /ef_mention/);
  const ring = java('RingNotice.java');
  assert.match(ring, /"ring_v2"/);
  assert.match(ring, /ef_ring/);
  assert.match(ring, /setVibrationPattern/);
  assert.match(ring, /FLAG_INSISTENT/);
  assert.ok(existsSync(java('NoticeSounds.java') ? new URL('../../../echofog-android-oss/app/src/main/java/org/echofog/android/NoticeSounds.java', import.meta.url) : ''));
});
