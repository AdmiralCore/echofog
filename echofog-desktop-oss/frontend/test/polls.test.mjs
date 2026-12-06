import test from 'node:test';
import assert from 'node:assert/strict';
import { pollOf, pollBars, nextChoices, canVote } from '../src/lib/polls.js';

test('a draft becomes a poll only within the limits', () => {
  assert.deepEqual(pollOf({ question: ' Куда? ', options: ['а', ' б ', ''], multi: 1 }), { question: 'Куда?', options: ['а', 'б'], multi: true });
  assert.equal(pollOf({ question: '', options: ['a', 'b'] }), null);
  assert.equal(pollOf({ question: 'q', options: ['a'] }), null);
  assert.equal(pollOf({ question: 'q', options: ['a', 'a'] }), null, 'repeated option');
  assert.equal(pollOf({ question: 'q', options: Array.from({ length: 11 }, (_, i) => 'o' + i) }), null);
  assert.equal(pollOf({ question: 'я'.repeat(301), options: ['a', 'b'] }), null);
  assert.notEqual(pollOf({ question: 'я'.repeat(300), options: ['ы'.repeat(100), 'b'] }), null, 'at the limits, counted in letters');
  assert.equal(pollOf({ question: 'q', options: ['a', 'b'.repeat(101)] }), null);
});

test('bars are shares of the people who voted', () => {
  const bars = pollBars({ voters: 3, mine: [1], options: [{ text: 'a', count: 1, by: ['x'] }, { text: 'b', count: 2, by: ['y', 'z'] }, { text: 'c', count: 0 }] });
  assert.deepEqual(bars.map((b) => b.pct), [33, 67, 0]);
  assert.deepEqual(bars.map((b) => b.mine), [false, true, false]);
  assert.deepEqual(bars[2].by, []);
  assert.deepEqual(pollBars({ voters: 0, options: [{ text: 'a', count: 0 }] })[0].pct, 0);
});

test('a press chooses, changes or withdraws', () => {
  const single = { multi: false, mine: [] };
  assert.deepEqual(nextChoices(single, 1), [1]);
  assert.deepEqual(nextChoices({ multi: false, mine: [1] }, 2), [2]);
  assert.deepEqual(nextChoices({ multi: false, mine: [1] }, 1), []);
  assert.deepEqual(nextChoices({ multi: true, mine: [2] }, 0), [0, 2]);
  assert.deepEqual(nextChoices({ multi: true, mine: [0, 2] }, 2), [0]);
});

test('a closed poll or a deleted message takes no vote', () => {
  assert.equal(canVote({ poll: { closed: false } }), true);
  assert.equal(canVote({ poll: { closed: true } }), false);
  assert.equal(canVote({ poll: { closed: false }, deleted: true }), false);
  assert.equal(canVote({}), false);
});
