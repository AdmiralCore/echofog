import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { badgeOf, fixesFor, leadOf, pathKind, titleOf } from '../src/lib/callpath.js';
import callpath from '../src/lib/i18n/ns/callpath.js';

const panel = readFileSync(new URL('../src/lib/components/call/CallPathPanel.svelte', import.meta.url), 'utf8');

const path = (relayed, links) => ({ inCall: true, relayed, members: links.map((link, i) => ({ peer: 'p' + i, link })) });

// A member the core reports as link "none" has no path yet (call_route=relay before the relay is
// up, or a direct route with no direct link): that is not a direct call (V2-CALLS-1, finding 2).
test('a path with no link is unknown, not direct', () => {
  const unknown = path(0, ['none']);
  assert.equal(pathKind(unknown), 'unknown');
  assert.equal(leadOf(unknown).key, 'callpath.lead.unknown');
  assert.equal(titleOf(unknown).key, 'callpath.titleUnknown');

  assert.equal(pathKind(path(0, [])), 'unknown', 'an empty roster is not a direct call either');
});

test('a direct path stays direct', () => {
  const direct = path(0, ['direct']);
  assert.equal(pathKind(direct), 'direct');
  assert.equal(leadOf(direct).key, 'callpath.lead.direct');
  assert.equal(titleOf(direct).key, 'callpath.titleDirect');
});

// A group where one member is reached directly and another has no path yet is not a direct call:
// the badge and the panel say that a part of the path is unknown (V2-CALLS-1, part 2).
test('a mixed group is not called direct', () => {
  const mixed = path(0, ['direct', 'none']);
  assert.equal(pathKind(mixed), 'mixed');
  assert.equal(leadOf(mixed).key, 'callpath.lead.mixed');
  assert.equal(titleOf(mixed).key, 'callpath.titleMixed');
  assert.equal(badgeOf(mixed), null, 'no badge claims the whole call is direct');
});

test('a path with a relay stays a relay path', () => {
  const relayed = { ...path(1, ['none']), reason: 'relay' };
  assert.equal(pathKind(relayed), 'relay');
  assert.equal(leadOf(relayed).key, 'callpath.lead.failed');
  assert.equal(titleOf(relayed).key, 'callpath.title');
});

// Protocol 2 does not try a direct connection yet: the panel says so and does not claim that one
// failed (CALL-RELAY-1). A tried and failed one keeps the old words.
test('a direct connection that was never tried is not called failed', () => {
  const never = { ...path(1, ['relay']), reason: 'nodirect' };
  assert.equal(leadOf(never).key, 'callpath.lead.nodirect');
  assert.deepEqual(fixesFor('nodirect'), [], 'no setting of the user helps');
  for (const lang of ['ru', 'en']) {
    for (const key of ['callpath.lead.nodirect', 'callpath.reason.nodirect']) {
      assert.ok(callpath[lang][key], `${lang} ${key}`);
    }
  }
  assert.equal(callpath.ru['callpath.lead.nodirect'],
    'Звонок идёт через узел: прямое соединение в этой версии ещё не включено.');
});

// The panel takes its title from the path kind: "not relayed" is not the same as "direct".
test('the panel does not call an unknown path direct', () => {
  assert.match(panel, /titleOf\(path\)/);
  assert.doesNotMatch(panel, /path\.relayed \? 'callpath\.title' : 'callpath\.titleDirect'/);
});
