import { test } from 'node:test';
import assert from 'node:assert/strict';

// SEC-REST-1b: deleting a profile also clears what the page kept of it; a refused deletion keeps everything.
const calls = [];
let refuse = false;
let forgot;
globalThis.__stub = (spec) => ({
  '../api.js': {
    App: {
      DeleteProfile: async (name, pw) => { calls.push(`delete ${name}`); if (refuse) throw new Error('wrong app password'); },
      GetProfiles: async () => { calls.push('profiles'); return []; },
    },
    waitForBridge: async () => {},
    errText: (e) => String(e),
  },
  '../traces.js': { forgetLocalTraces: (_, name) => { calls.push('forget'); forgot = name; return 0; } },
  '../i18n/index.js': { tr: (k) => k },
  '../uilog.js': { log: () => {} },
  './protocol.js': { loadProtocol: async () => {} },
})[spec] || {};
const session = await import('../src/lib/stores/session.js?stubbed');

test('removing a profile clears the page storage after the profile is gone', async () => {
  calls.length = 0;
  refuse = false;
  await session.removeProfile('p', 'pw');
  assert.deepEqual(calls.slice(0, 2), ['delete p', 'forget']);
  assert.equal(forgot, 'p', 'the traces of that profile are named');
});

test('a refused deletion leaves the page storage alone', async () => {
  calls.length = 0;
  refuse = true;
  await assert.rejects(() => session.removeProfile('p', 'bad'));
  assert.ok(!calls.includes('forget'), `cleared after a refused deletion: ${calls}`);
});
