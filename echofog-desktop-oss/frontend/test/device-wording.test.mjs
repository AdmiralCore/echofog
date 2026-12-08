import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// These texts are shown on the phone too: they name the device, not a computer.
const shared = {
  access: ['access.addressNote'],
  anon: ['anon.hint'],
  call: ['call.st.verdict.decoder'],
  callpath: ['callpath.reason.checking', 'callpath.fix.forward', 'callpath.fix.forwardAny'],
  chats: ['chats.confirm.deleteContact'],
  files: ['files.st.unknown'],
  lan: ['lan.state.off', 'lan.locked.anonymous'],
  nat: ['nat.title', 'nat.connecting', 'nat.forward.d'],
  netproxy: ['netproxy.calls.directWarn'],
};

test('shared texts do not call the device a computer', () => {
  for (const [ns, keys] of Object.entries(shared)) {
    const lines = readFileSync(new URL(`../src/lib/i18n/ns/${ns}.js`, import.meta.url), 'utf8').split('\n');
    for (const key of keys) {
      const found = lines.filter((l) => l.trim().startsWith(`'${key}':`));
      assert.ok(found.length > 0, `${key} is gone`);
      for (const l of found) assert.doesNotMatch(l, /this computer|компьютер/i, key);
    }
  }
});
