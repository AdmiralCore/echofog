import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import avatarLive from '../src/lib/i18n/ns/avatarlive.js';

// Live avatars (MSG-AVA-1, docs/protocol/v2/avatars-live.md): the screen's part. The receiver is the judge here too.

const storage = new Map();
globalThis.localStorage = {
  getItem: (k) => (storage.has(k) ? storage.get(k) : null),
  setItem: (k, v) => storage.set(k, String(v)),
  removeItem: (k) => storage.delete(k),
};
const A = await import('../src/lib/avatarlive.js');
const S = await import('../src/lib/stores/avatarlive.js');

const b64 = (bytes) => Buffer.from(bytes).toString('base64');
function png(w, h, size = 300) {
  const b = Buffer.alloc(Math.max(size, 24));
  Buffer.from('89504e470d0a1a0a', 'hex').copy(b, 0);
  b.writeUInt32BE(13, 8);
  b.write('IHDR', 12, 'latin1');
  b.writeUInt32BE(w, 16);
  b.writeUInt32BE(h, 20);
  return b;
}
function webp(w, h) {
  const b = Buffer.alloc(40);
  b.write('RIFF', 0, 'latin1');
  b.write('WEBP', 8, 'latin1');
  b.write('VP8X', 12, 'latin1');
  b.writeUInt32LE(10, 16);
  b.writeUIntLE(w - 1, 24, 3);
  b.writeUIntLE(h - 1, 27, 3);
  return b;
}
const entry = (poses) => ({ node: 'n1', poses: [...poses, ...Array(6 - poses.length).fill('')] });

test('the limits are the numbers of the spec', () => {
  assert.equal(A.MAX_POSES, 6);
  assert.equal(A.MAX_POSE_BYTES, 43008);
  assert.equal(A.MAX_SET_BYTES, 262144);
  assert.equal(A.MAX_SIDE, 512);
  assert.ok(A.MAX_POSES * A.MAX_POSE_BYTES <= A.MAX_SET_BYTES);
  assert.ok(A.POSE_HOLD >= 334, 'three changes a second at most');
});

test('the receiver judges a set again: a forged one is dropped whole', () => {
  const ok = entry([b64(png(64, 64)), b64(png(64, 64, 500))]);
  assert.ok(A.readSet(ok), 'a good set is taken');
  // ten megabytes in one pose
  assert.equal(A.readSet(entry([b64(png(64, 64, 10 << 20))])), null);
  // fifty poses
  assert.equal(A.readSet({ node: 'n1', poses: Array(50).fill(b64(png(32, 32))) }), null);
  // wrong format, a huge claim, a claim of nothing, a body that is not base64
  assert.equal(A.readSet(entry([b64(Buffer.from('GIF89a' + 'x'.repeat(100)))])), null);
  assert.equal(A.readSet(entry([b64(png(30000, 30000))])), null);
  assert.equal(A.readSet(entry([b64(png(513, 10))])), null);
  assert.equal(A.readSet(entry([b64(png(0, 0))])), null);
  assert.equal(A.readSet(entry(['***'])), null);
  assert.ok(A.readSet(entry([b64(png(512, 512)), b64(webp(512, 512))])), 'the limit is inclusive');
  assert.equal(A.readSet(entry([b64(png(512, 512)), b64(webp(513, 512))])), null);
  for (const junk of [null, undefined, 5, 'x', [], {}, { node: 'n', poses: 'x' }, { node: 'n' }]) assert.equal(A.readSet(junk), null);
});

test('a picture that animates by itself is refused: it could flash faster than three times a second', () => {
  const apng = Buffer.concat([png(64, 64, 33), Buffer.from([0, 0, 0, 8]), Buffer.from('acTL', 'latin1'), Buffer.alloc(8), Buffer.alloc(4), Buffer.alloc(100)]);
  const anim = webp(64, 64);
  anim[20] |= 0x02; // the animation flag of VP8X
  assert.equal(A.checkFile(apng), 'format', 'APNG');
  assert.equal(A.checkFile(anim), 'format', 'animated WebP');
  assert.equal(A.readSet(entry([b64(png(64, 64)), b64(apng)])), null);
  assert.equal(A.readSet(entry([b64(png(64, 64)), b64(anim)])), null);
  const still = webp(64, 64);
  assert.equal(A.checkFile(still), '', 'a still WebP stays');
  assert.equal(A.checkFile(png(64, 64, 400)), '', 'a PNG without acTL stays');
});

test('a set is live with the first two poses; one pose is a still picture; none is the ordinary avatar', () => {
  const still = A.readSet(entry([b64(png(64, 64))]));
  const live = A.readSet(entry([b64(png(64, 64)), b64(png(64, 64, 400))]));
  const headless = A.readSet(entry(['', b64(png(64, 64))]));
  assert.equal(A.isLive(still), false);
  assert.equal(A.isLive(live), true);
  assert.equal(headless, null, 'a set without its first pose shows the ordinary avatar');
  assert.equal(A.isLive(null), false);
  assert.match(still.poses[0], /^data:image\/png;base64,/);
});

test('the pose follows the voice of the call: silent is slot 0, speaking is a band of the others', () => {
  const two = A.readSet(entry([b64(png(8, 8)), b64(png(8, 8, 301))]));
  assert.equal(A.pickSlot(two, false, 0), 0);
  assert.equal(A.pickSlot(two, true, 0.05), 1);
  assert.equal(A.pickSlot(two, true, 1), 1, 'two poses: the speaking pose is always slot 1');
  const four = A.readSet(entry([b64(png(8, 8)), b64(png(8, 8, 301)), b64(png(8, 8, 302)), b64(png(8, 8, 303))]));
  assert.equal(A.pickSlot(four, false, 0.9), 0, 'not speaking, whatever the last level was');
  assert.equal(A.pickSlot(four, true, 0.05), 1);
  assert.equal(A.pickSlot(four, true, 0.5), 2);
  assert.equal(A.pickSlot(four, true, 1), 3);
  const gap = A.readSet(entry([b64(png(8, 8)), '', b64(png(8, 8, 302))]));
  assert.equal(A.pickSlot(gap, true, 1), 2, 'only the slots that are there are chosen from');
  assert.equal(A.pickSlot(null, true, 1), -1);
});

test('the pose is held 350 ms: it never changes more than three times a second, however the voice jumps', () => {
  const g = A.poseGate();
  let t = 0;
  let cur = g.step(0, t);
  assert.equal(cur, 0);
  const changes = [];
  for (let i = 0; i < 400; i++) { // 20 s of a voice that flips every 50 ms
    t += 50;
    const next = g.step(i % 2 ? 0 : 1, t);
    if (next !== cur) { changes.push(t); cur = next; }
  }
  for (let i = 0; i < changes.length; i++) {
    const inSecond = changes.filter((x) => x >= changes[i] && x < changes[i] + 1000).length;
    assert.ok(inSecond <= 3, `${inSecond} changes within a second at ${changes[i]}`);
  }
  assert.ok(changes.length > 20, 'it still follows the voice');
  const first = A.poseGate();
  assert.equal(first.step(1, 5), 1, 'the first change after a still period is at once');
});

test('reduced motion is a cut; otherwise a fade of at most 120 ms, never a bounce', () => {
  assert.equal(A.fadeMs(true), 0);
  assert.ok(A.fadeMs(false) > 0 && A.fadeMs(false) <= 120);
  assert.equal(A.bounce(true), false);
  assert.equal(A.bounce(false), false, 'no bounce or zoom in any mode');
});

test('the switch turns it off: the ordinary avatar is shown for everybody', () => {
  const live = A.readSet(entry([b64(png(8, 8)), b64(png(8, 8, 301))]));
  assert.equal(A.shownSet(live, true), live);
  assert.equal(A.shownSet(live, false), null);
  storage.clear();
  assert.equal(S.liveAvatarsReadSwitch(), true, 'on by default');
  S.liveAvatarsOn.set(false);
  assert.equal(storage.get('echofog.avatarLive'), '0');
  assert.equal(S.liveAvatarsReadSwitch(), false);
  S.liveAvatarsOn.set(true);
});

test('what is sent is the pictures, once; the voice is not read and nothing goes out for it', async () => {
  const calls = [];
  const api = { GroupAvatarPose: async (...a) => { calls.push(a); }, GroupAvatars: async () => [] };
  const ok = await S.publishPoses(api, ['g1', 'g2'], [b64(png(8, 8)), b64(png(8, 8)), ''], {});
  assert.equal(ok.failed.length, 0);
  assert.deepEqual(calls.map((c) => c.slice(0, 2).join('/')).sort(), ['g1/0', 'g1/1', 'g2/0', 'g2/1'], 'an empty slot that was empty is not a record');
  assert.ok(calls.every((c) => c[2] !== ''));
  // the logic of the screen holds no way out: no binding, no event, no socket
  for (const f of ['../src/lib/avatarlive.js', '../src/lib/components/call/LiveAvatar.svelte']) {
    const src = readFileSync(new URL(f, import.meta.url), 'utf8');
    assert.doesNotMatch(src, /\bApp\./, `${f} calls a binding`);
    assert.doesNotMatch(src, /window\.go|EventsEmit|fetch\(|WebSocket|sendBeacon|RTCDataChannel/, `${f} reaches the network`);
  }
  const store = readFileSync(new URL('../src/lib/stores/avatarlive.js', import.meta.url), 'utf8');
  assert.doesNotMatch(store, /speakLevels|callState|getUserMedia|AudioContext|Analyser/, 'the store does not read the voice');
  assert.deepEqual([...new Set([...store.matchAll(/\b(?:api|app\(\))\.(\w+)/g)].map((m) => m[1]))].sort(), ['GroupAvatarPose', 'GroupAvatars']);
});

test('only the poses that changed are sent: the log keeps every record, so a repeated apply must cost nothing', async () => {
  const calls = [];
  const api = { GroupAvatarPose: async (...a) => { calls.push(a.slice(0, 2).join('/')); }, GroupAvatars: async () => [] };
  const p0 = b64(png(8, 8)), p1 = b64(png(9, 9));
  const same = [p0, p1, '', '', '', ''];
  await S.publishPoses(api, ['g1'], same, { g1: same });
  assert.deepEqual(calls, [], 'the same set again sends nothing');
  await S.publishPoses(api, ['g1'], [p0, b64(png(10, 10)), '', '', '', ''], { g1: same });
  assert.deepEqual(calls, ['g1/1'], 'one picture changed: one record');
  calls.length = 0;
  await S.publishPoses(api, ['g1', 'g2'], [p0, '', '', '', '', ''], { g1: same });
  assert.deepEqual(calls.sort(), ['g1/1', 'g2/0'], 'a removal is sent where the pose was; a group with no set gets the whole of it');
});

test('a pose that the app refuses is a failure of that group, not of the rest', async () => {
  const api = { GroupAvatarPose: async (g) => { if (g === 'g2') throw new Error('Картинка не подходит'); }, GroupAvatars: async () => [] };
  const r = await S.publishPoses(api, ['g1', 'g2'], [b64(png(8, 8)), b64(png(8, 8))], {});
  assert.deepEqual(r.failed.map((f) => f.group), ['g2']);
  assert.match(r.failed[0].message, /не подходит/);
});

test('a local file is checked before it is sent: format, size, claim', () => {
  assert.equal(A.checkFile(png(64, 64)), '');
  assert.equal(A.checkFile(webp(64, 64)), '');
  assert.equal(A.checkFile(png(64, 64, A.MAX_POSE_BYTES + 1)), 'big');
  assert.equal(A.checkFile(png(600, 64)), 'size');
  assert.equal(A.checkFile(Buffer.from('plain text file')), 'format');
});

test('every key is in ru and en, and the Russian is in the neutral form', () => {
  const keys = (l) => Object.keys(avatarLive[l]).sort();
  assert.deepEqual(keys('en'), keys('ru'));
  for (const k of ['avatarLive.title', 'avatarLive.hint', 'avatarLive.switch', 'avatarLive.overStream', 'avatarLive.add', 'avatarLive.remove',
    'avatarLive.tooBig', 'avatarLive.bad', 'avatarLive.full', 'avatarLive.saved', 'avatarLive.apply', 'avatarLive.slot.0', 'avatarLive.slot.1',
    'avatarLive.slot.2', 'avatarLive.slot.3', 'avatarLive.slot.4', 'avatarLive.slot.5']) {
    assert.ok(avatarLive.en[k] && avatarLive.ru[k], k);
    assert.match(avatarLive.ru[k], /[А-Яа-яЁё]/, k);
  }
  for (const v of Object.values(avatarLive.ru)) assert.doesNotMatch(v, /\b(?:сделал|сделала|выбрал|выбрала|добавил|добавила|загрузил|загрузила)\b/i);
});
