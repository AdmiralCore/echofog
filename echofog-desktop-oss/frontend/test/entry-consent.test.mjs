import test from 'node:test';
import assert from 'node:assert/strict';

const { withEntryConsent } = await import('../src/lib/stores/entryconsent.js');
const { dialog, answer } = await import('../src/lib/stores/dialog.js');

async function redeem(yes) {
  const allowed = [];
  globalThis.__allow = (l) => allowed.push(l);
  let tries = 0;
  let asked = 0;
  const stop = dialog.subscribe((d) => {
    if (d) { asked++; queueMicrotask(() => answer(yes)); }
  });
  const run = async () => {
    if (++tries === 1) throw 'entry-needs-consent';
    return 'joined';
  };
  const out = await withEntryConsent('the link', run).catch((e) => e);
  if (typeof stop === 'function') stop();
  return { out, allowed, tries, asked };
}

test('"connect" records the consent and redeems the link again', async () => {
  assert.deepEqual(await redeem(true), { out: 'joined', allowed: ['the link'], tries: 2, asked: 1 });
});

test('"cancel" connects to nothing', async () => {
  const r = await redeem(false);
  assert.ok(r.out instanceof Error);
  assert.deepEqual([r.allowed, r.tries, r.asked], [[], 1, 1]);
});
