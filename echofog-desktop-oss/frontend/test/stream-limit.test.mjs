import { test } from 'node:test';
import assert from 'node:assert/strict';
import { nativeLimit } from '../src/lib/services/streamrates.js';
import call from '../src/lib/i18n/ns/call.js';

// STREAM-120-1: why the app's own capture goes out under the chosen quality, as the window says it.
// A cap the captured monitor sets is not the viewers' screens: with nobody watching, the window said
// "matched to the viewers' screens".
test('every reason the capture gives has its own line', () => {
  assert.equal(nativeLimit('bitrate'), 'bandwidth');
  assert.equal(nativeLimit('screens'), 'screens');
  assert.equal(nativeLimit('source'), 'source');
  assert.equal(nativeLimit('quality'), 'quality');
  assert.equal(nativeLimit(''), '');
  assert.equal(nativeLimit(undefined), '');
  for (const lang of ['en', 'ru']) {
    for (const reason of ['bandwidth', 'screens', 'source', 'quality']) {
      assert.ok(call[lang]['call.enc.limit.' + reason], `${lang}: ${reason}`);
    }
    assert.notEqual(call[lang]['call.enc.limit.source'], call[lang]['call.enc.limit.screens']);
  }
});
