import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { muteLeft, muteWhen, muteCountdown, watchTimeout } from '../src/lib/timeout.js';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const at = (y, mo, d, h, mi, s = 0) => new Date(y, mo - 1, d, h, mi, s).getTime();

test('the seconds left of a timeout, rounded up, never below zero', () => {
  const until = at(2026, 12, 4, 15, 30) / 1000;
  assert.equal(muteLeft(until, at(2026, 12, 4, 15, 29)), 60);
  assert.equal(muteLeft(until, at(2026, 12, 4, 15, 29, 59) + 500), 1);
  assert.equal(muteLeft(until, at(2026, 12, 4, 15, 30)), 0);
  assert.equal(muteLeft(until, at(2026, 12, 4, 16, 0)), 0);
  assert.equal(muteLeft(0, at(2026, 12, 4, 16, 0)), 0);
});

test('the end of a timeout is a time today and a date with a time another day', () => {
  const now = at(2026, 12, 4, 10, 0);
  assert.equal(muteWhen(at(2026, 12, 4, 15, 30) / 1000, now, 'ru-RU'), '15:30');
  assert.match(muteWhen(at(2026, 12, 11, 9, 5) / 1000, now, 'ru-RU'), /^11\.12.*09:05$/);
});

test('the countdown reads as minutes and seconds, with hours from one hour up', () => {
  assert.equal(muteCountdown(5), '0:05');
  assert.equal(muteCountdown(599), '9:59');
  assert.equal(muteCountdown(3600), '1:00:00');
  assert.equal(muteCountdown(7 * 86400), '168:00:00');
});

/** A clock the test moves by hand. */
function fakeClock(start) {
  const c = { t: start, beats: new Map(), next: 1 };
  return {
    now: () => c.t,
    every: (fn) => { c.beats.set(c.next, fn); return c.next++; },
    stop: (h) => c.beats.delete(h),
    pass(ms) { for (let i = 0; i < ms / 1000; i++) { c.t += 1000; for (const fn of [...c.beats.values()]) fn(); } },
    running: () => c.beats.size,
  };
}

test('a running timeout counts down each second and says once that it ended', () => {
  const clock = fakeClock(at(2026, 12, 4, 10, 0));
  const seen = [];
  let ended = 0;
  watchTimeout(clock.now() / 1000 + 3, (s) => seen.push(s), () => ended++, clock);
  clock.pass(10_000);
  assert.deepEqual(seen, [3, 2, 1, 0]);
  assert.equal(ended, 1);
  assert.equal(clock.running(), 0, 'no timer is left');
});

test('no timeout starts no timer; stopping a watch stops its timer without an end', () => {
  const clock = fakeClock(at(2026, 12, 4, 10, 0));
  let ended = 0;
  watchTimeout(0, () => {}, () => ended++, clock);
  assert.equal(clock.running(), 0);
  const stop = watchTimeout(clock.now() / 1000 + 100, () => {}, () => ended++, clock);
  assert.equal(clock.running(), 1);
  stop();
  assert.equal(clock.running(), 0);
  assert.equal(ended, 0);
});

test('the window says until when, counts down, hides the message field and reloads at the end', () => {
  const ru = read('../src/lib/i18n/ns/chats.js');
  assert.match(ru, /'chats\.to\.mine': 'Вы не можете писать до \{when\} · осталось \{left\}'/);
  assert.match(ru, /'chats\.to\.mine': 'You cannot write until \{when\} · \{left\} left'/);
  const view = read('../src/lib/views/Conversation.svelte');
  assert.match(view, /watchTimeout\(until,[\s\S]{0,200}loadChats\(\)[\s\S]{0,80}loadChannels\(\)/);
  const bar = view.indexOf('{:else if muteSecs > 0}');
  assert.ok(bar > 0 && bar < view.indexOf('<Composer bind:this'), 'the line stands in place of the message field');
  assert.match(view.slice(bar, bar + 400), /chats\.to\.mine[\s\S]*muteWhen\([\s\S]*muteCountdown\(muteSecs\)/);
});
