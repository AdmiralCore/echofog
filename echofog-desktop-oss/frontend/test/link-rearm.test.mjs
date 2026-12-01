import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// FREEZE-1e item 2: the link coming up re-arms the watch (so a link that is up with no frame is judged again). This
// guards the re-arm itself: removing it from linkUp, or no longer calling linkUp from the two places that say the
// link is up, must turn this red. (A guard test: it is green on the fix, since the re-arm is the fix.)
const service = readFileSync(new URL('../src/lib/services/call.service.js', import.meta.url), 'utf8');
const linkUp = () => {
  const s = service.indexOf('  linkUp() {');
  return service.slice(s, service.indexOf('\n  }\n', s) + 4);
};

test('linkUp re-arms the watch and brings the link up', () => {
  const body = linkUp();
  assert.match(body, /this\.link\?\.up\(\)/, 'the keeper stops its tries');
  assert.match(body, /this\.stall\?\.reset\(\)/, 'the watch re-arms: a link that is up with no frame is judged again');
});

test('the two places that say the link is up both go through linkUp', () => {
  assert.match(service, /EventsOn\('call:media_link', \(\{ up \} = \{\}\) => \(up \? this\.linkUp\(\) : this\.link\?\.lost\(\)\)\)/);
  assert.match(service, /st === 'connected' && this\.pc === pc\) this\.linkUp\(\)/);
});
