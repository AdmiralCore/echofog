import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { installDom, fakeClock, spyComponent, mount, unmountAll, byClass, byTag, flush } from './ui-harness.mjs';

// The wiring of the live avatars (MSG-AVA-1): the real components LiveAvatar, ParticipantTile and StreamTile and the
// event handler of the call store are mounted on a fake DOM and a fake clock, with the node and the call as stand-ins.
// What each test guards: the pose follows the call's voice level, the viewer switch, the 350 ms hold, the fade, the
// tile passing the speaking flag, the stream corner conditions and the node "avatar" event reaching the screen.

installDom();
const clock = fakeClock();
const storage = new Map();
globalThis.localStorage = { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) };

const { writable } = await import('./svelte-store-stub.mjs');
const nodeCalls = [];
const SETS = {};
globalThis.window = Object.assign(globalThis.window, {
  go: { main: { App: { GroupAvatars: async (g) => { nodeCalls.push(g); return SETS[g] || []; } } } },
});

const callState = writable({});
const speakLevels = writable({});
const peerInfo = writable({ chatId: '' });
const Spy = spyComponent;
const stubs = {
  '../ui/Avatar.svelte': { default: Spy('avatar') },
  '../ui/Icon.svelte': { default: Spy('icon') },
  './VideoView.svelte': { default: Spy('video') },
  './TileBackdrop.svelte': { default: Spy('backdrop') },
  './StreamStats.svelte': { default: Spy('stats') },
  './StageOverlay.svelte': { default: Spy('overlay') },
  './RewindBar.svelte': { default: Spy('rewind') },
  './CameraPip.svelte': { default: Spy('pip') },
  // the account behind a member of a call: 'bob-phone' is a device of bob, everybody else is their own
  '../../stores/callnodes.js': { accountOf: writable((id) => (id === 'bob-phone' ? 'bob' : id)) },
  '../../stores/call.store.js': { peerInfo, whisperers: writable([]), roomSwitches: writable({ whisper: false }) },
  '../../services/call.service.js': { callState, speakLevels, videoStreams: writable({}), callService: { streamFor: () => null, soundSlotOf: () => null } },
  '../../callevents.js': { callBus: { on: () => () => {} } },
  '../../stores/peers.store.js': { peerName: writable((p) => p), peerAvatar: writable(() => ''), colorFor: () => '#888' },
  '../../stores/backdrops.js': { backdropOf: writable(() => null) },
  '../../services/streamlog.js': { recordings: writable({}), startRecording() {}, stopRecording() {} },
  './autohide.js': { autohide: () => ({ destroy() {} }) },
  '../../i18n/index.js': { t: writable((k) => k) },
};
globalThis.__stub = (spec) => stubs[spec] || {};

const { default: LiveAvatar } = await import('../src/lib/components/call/LiveAvatar.svelte');
const { default: ParticipantTile } = await import('../src/lib/components/call/ParticipantTile.svelte');
const { default: StreamTile } = await import('../src/lib/components/call/StreamTile.svelte');
const { liveAvatarsOn, avatarOverStream } = await import('../src/lib/stores/avatarlive.js');
const { reduceMotionPref } = await import('../src/lib/stores/feed.js');

function png(w) {
  const b = Buffer.alloc(300);
  Buffer.from('89504e470d0a1a0a', 'hex').copy(b, 0);
  b.writeUInt32BE(13, 8);
  b.write('IHDR', 12, 'latin1');
  b.writeUInt32BE(w, 16);
  b.writeUInt32BE(64, 20);
  return b.toString('base64');
}
const POSES = [png(64), png(65), png(66), png(67)];
let n = 0;
/** a group whose member `bob` has the set of the first `k` poses; the screen asks the node for it */
function group(k = 3, who = 'bob') {
  const g = `grp${++n}`;
  SETS[g] = k ? [{ node: who, poses: [...POSES.slice(0, k), ...Array(6 - k).fill('')] }] : [];
  peerInfo.set({ chatId: `g:${g}` });
  return g;
}
const settle = async () => { for (let i = 0; i < 6; i++) await Promise.resolve(); flush(); };
/** the slot of the picture that is shown now (-1: none) */
const shown = (root) => {
  const on = byClass(root, 'on');
  return on.length === 1 ? POSES.findIndex((p) => on[0].attrs.src.endsWith(p)) : -1;
};
const ordinary = (root) => byTag(root, 'i').filter((e) => e.attrs['data-spy'] === 'avatar').length;

afterEach(unmountAll);
beforeEach(() => {
  liveAvatarsOn.set(true);
  avatarOverStream.set(false);
  reduceMotionPref.set(false);
  nodeCalls.length = 0;
});

test('LiveAvatar: silent shows the first pose, a voice shows the other poses by its level', async () => {
  group(3);
  const m = mount(LiveAvatar, { peer: 'bob', name: 'Bob', speaking: false, level: 0 });
  await settle();
  assert.equal(shown(m.target), 0, 'silent: slot 0');
  assert.equal(byClass(m.target, 'lavatar')[0].attrs['data-live'], '1');
  m.set({ speaking: true, level: 0.9 });
  assert.equal(shown(m.target), 2, 'loud: the last band');
  clock.advance(400);
  m.set({ level: 0.1 });
  assert.equal(shown(m.target), 1, 'quiet voice: the first band');
  clock.advance(400);
  m.set({ speaking: false });
  assert.equal(shown(m.target), 0, 'silent again: slot 0');
});

test('LiveAvatar: a member named by a device gets the set of the account behind it', async () => {
  group(3);
  const m = mount(LiveAvatar, { peer: 'bob-phone', name: 'Bob', speaking: false, level: 0 });
  await settle();
  assert.equal(shown(m.target), 0);
});

test('LiveAvatar: no set shows the ordinary avatar; a set of one pose does not move', async () => {
  group(0);
  let m = mount(LiveAvatar, { peer: 'bob', name: 'Bob' });
  await settle();
  assert.equal(byClass(m.target, 'lavatar').length, 0);
  assert.equal(ordinary(m.target), 1);
  group(1);
  m = mount(LiveAvatar, { peer: 'bob', name: 'Bob', speaking: true, level: 1 });
  await settle();
  assert.equal(byClass(m.target, 'lavatar')[0].attrs['data-live'], '0');
  assert.equal(shown(m.target), 0, 'one pose: always that one');
});

test('LiveAvatar: the viewer switch puts the ordinary avatar back for everybody and brings the poses back', async () => {
  group(3);
  const m = mount(LiveAvatar, { peer: 'bob', name: 'Bob', speaking: true, level: 0.9 });
  await settle();
  assert.equal(shown(m.target), 2);
  liveAvatarsOn.set(false);
  flush();
  assert.equal(byClass(m.target, 'lavatar').length, 0, 'off: no poses');
  assert.equal(ordinary(m.target), 1, 'off: the ordinary avatar');
  liveAvatarsOn.set(true);
  flush();
  assert.equal(byClass(m.target, 'lavatar').length, 1);
});

test('LiveAvatar: a voice that jumps every 50 ms moves the pose at most three times in any second', async () => {
  group(4);
  const m = mount(LiveAvatar, { peer: 'bob', name: 'Bob', speaking: true, level: 0.1 });
  await settle();
  const changes = [];
  let last = shown(m.target);
  for (let i = 0; i < 100; i++) {
    clock.advance(50);
    m.set({ speaking: i % 7 !== 0, level: i % 2 ? 0.05 : 0.95 });
    const s = shown(m.target);
    if (s !== last) { changes.push(clock.now()); last = s; }
  }
  assert.ok(changes.length >= 5, `the pose follows the voice (${changes.length} changes)`);
  for (let i = 0; i + 3 < changes.length; i++) assert.ok(changes[i + 3] - changes[i] >= 1000, `no four changes inside one second (${changes.slice(i, i + 4)})`);
});

test('LiveAvatar: a pose that must wait for its hold comes by itself when the hold is over', async () => {
  group(3);
  const m = mount(LiveAvatar, { peer: 'bob', name: 'Bob', speaking: true, level: 0.9 });
  await settle();
  clock.advance(1000);
  m.set({ level: 0.1 });
  assert.equal(shown(m.target), 1);
  m.set({ level: 0.9 });
  clock.advance(100);
  assert.equal(shown(m.target), 1, 'held');
  clock.advance(400);
  assert.equal(shown(m.target), 2, 'the timer set it after the hold, with no new voice update');
});

test('LiveAvatar: the fade is at most 120 ms and a cut when motion is reduced', async () => {
  group(3);
  const m = mount(LiveAvatar, { peer: 'bob', name: 'Bob', speaking: true, level: 0.9 });
  await settle();
  const ms = () => byTag(m.target, 'img').map((i) => parseInt(i.styleProps['transition-duration'], 10));
  assert.ok(ms().length === 3 && ms().every((d) => d > 0 && d <= 120), `fade ${ms()}`);
  reduceMotionPref.set(true);
  flush();
  assert.deepEqual(ms(), [0, 0, 0], 'reduced motion: a cut');
});

const silent = { self: 'me', speaking: {}, isMicMuted: false, isDeafened: false, localMuted: {}, coordinator: '', whisperTo: '' };
function tile() {
  callState.set({ ...silent, speaking: { bob: true } });
  speakLevels.set({ bob: 0.9 });
  return mount(ParticipantTile, { peer: 'bob' });
}

test('ParticipantTile: the avatar gets the speaking flag and the level of the call', async () => {
  group(3);
  const m = tile();
  await settle();
  assert.equal(shown(m.target), 2, 'speaking at 0.9: the loud pose');
  callState.set(silent);
  clock.advance(400);
  flush();
  assert.equal(shown(m.target), 0, 'silent: the first pose');
});

test('ParticipantTile: the level of the voice picks the pose', async () => {
  group(3);
  const m = tile();
  await settle();
  clock.advance(1000);
  speakLevels.set({ bob: 0.1 });
  flush();
  assert.equal(shown(m.target), 1, 'a quiet voice: the first band');
});

function stream(st = {}) {
  callState.set({ self: 'me', watching: ['s1'], speaking: { bob: true }, streamVolume: {}, pip: {}, screenStreamId: '', screenAudio: false, screenNative: false, ...st });
  speakLevels.set({ bob: 0.9 });
  return mount(StreamTile, { stream: { streamId: 's1', broadcaster: 'bob', mediaType: 'screen', width: 1920, height: 1080, fps: 60 } });
}

test('StreamTile: the corner avatar needs both viewer switches and a stream that is watched', async () => {
  const cases = [
    // overStream, liveOn, watching, corner expected
    [true, true, true, 1],
    [false, true, true, 0],
    [true, false, true, 0],
    [true, true, false, 0],
  ];
  for (const [over, live, watch, want] of cases) {
    group(3);
    avatarOverStream.set(over);
    liveAvatarsOn.set(live);
    const m = stream({ watching: watch ? ['s1'] : [] });
    await settle();
    assert.equal(byClass(m.target, 'corner').length, want, `over=${over} live=${live} watching=${watch}`);
    assert.equal(byClass(m.target, 'pointer-events-none').length, want, 'no empty box either');
    if (want) assert.equal(shown(m.target), 2, 'the corner follows the voice of the one who shares');
  }
});

// the call store: the node "avatar" event refreshes the sets, and does not enter the call bus
const handlers = {};
const bus = [];
Object.assign(stubs, {
  '../callevents.js': { callBus: { on() {} }, dispatchGroupEvent: (e) => bus.push(e) },
  '../callelsewhere.js': await import('../src/lib/callelsewhere.js'),
  '../services/call.service.js': { callService: { ensureEvents() {} }, callState },
  '@wailsjs/go/main/App': {},
  '@wailsjs/runtime/runtime': { EventsOn: (name, fn) => { handlers[name] = fn; } },
  './peers.store.js': {},
  './callnodes.js': { followCallPeople: () => () => {} },
  '../i18n/index.js': { tr: (k) => k },
  '../call-errors.js': {},
  '../api.js': { App: {} },
  '../dice.js': {},
  '../door.js': {},
});
const store = await import('../src/lib/stores/call.store.js?stubbed');

test('call store: an avatar event of the node reloads the sets of that group and stays out of the call bus', async () => {
  store.initCallEvents();
  assert.equal(typeof handlers['group:event'], 'function');
  const g = group(3);
  nodeCalls.length = 0;
  handlers['group:event']({ kind: 'avatar', groupId: g });
  await settle();
  assert.deepEqual(nodeCalls, [g], 'the node was asked for the sets of the group');
  assert.equal(bus.length, 0, 'not a call event');
  handlers['group:event']({ kind: 'callthrow', groupId: g });
  assert.equal(nodeCalls.length, 1, 'another kind does not reload the sets');
});
