import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { writable, get } from './svelte-store-stub.mjs';
import * as labels from '../src/lib/labels.js';

// VOICE-UI-1: a voice room of the open group shows who is in it. The roster comes from the core (ChatVoiceRoster,
// GroupVoice) and is read with the channels, again on a join or a leave of mine, and on the 20-second tick.
// The real store runs here; its imports are stubbed (see hooks.mjs, `?stubbed`).

const CHANNELS = [
  { id: 't1', name: 'general', voice: false, category: false },
  { id: 'v1', name: 'Room', voice: true, category: false, call: { members: ['STALE'] } },
  { id: 'c1', name: 'Heading', voice: false, category: true },
];
const rosters = {}; // voice channel id -> peer ids the core reports now; 'broken' makes the read fail
const calls = [];
const App = new Proxy({}, {
  get: (_, name) => (ref, channel) => {
    calls.push([name, channel]);
    if (name === 'ChatChannels') return Promise.resolve(CHANNELS);
    if (name === 'ChatMainChannel') return Promise.resolve({});
    if (name === 'ChatVoiceRoster') {
      if (rosters[channel] === 'broken') return Promise.reject(new Error('core says no'));
      return Promise.resolve((rosters[channel] || []).map((peerId) => ({ peerId, muted: false })));
    }
    return Promise.resolve(null);
  },
});

globalThis.localStorage = { getItem: () => null, setItem() {} };
const stubs = {
  '../api.js': { App, on: () => () => {}, errText: (err, fallback) => (err && err.message) || fallback },
  '../sounds.js': { play() {} },
  '../services/call.service.js': { callState: writable({ inCall: false }) },
  './call.store.js': { ringIncoming() {}, incomingCall: writable(null), declineIncomingCall() {}, convergeGroupCall() {}, peerInfo: writable({}) },
  '../i18n/index.js': { tr: (k) => k, lang: writable('ru') },
  '../labels.js': labels,
  './files.js': { clearTransfers() {}, onGroupPost() {} },
  './saved.js': { saved: writable(new Set()) },
  './feed.js': { reactionGate: () => true },
};
globalThis.__stub = (spec) => stubs[spec] || {};
const store = await import('../src/lib/stores/chats.js?stubbed');

const settle = () => new Promise((r) => setTimeout(r, 5));
const voiceAsked = () => calls.filter((c) => c[0] === 'ChatVoiceRoster').map((c) => c[1]);

function group() {
  return {
    id: 'g:G1', kind: 'group', groupKind: 'group', ref: { kind: 'group', id: 'G1' }, groupId: 'G1', peerId: '', pubKey: '',
    name: 'Space', online: true, blocked: false, request: false, myRole: '', members: 3, avatar: '',
    can: {}, readOnly: false, last: '', lastId: '', ts: 0, unread: 0, upgraded: true, requests: 0, pending: '',
  };
}

function reset() {
  calls.length = 0;
  for (const k of Object.keys(rosters)) delete rosters[k];
  store.chatError.set('');
  store.chats.set([group()]);
  store.activeId.set('g:G1');
}

test('the roster of each voice room is read with the channels, and no text channel is asked', async () => {
  reset();
  rosters.v1 = ['P1', 'P2'];
  await store.loadChannels();
  await settle();
  assert.deepEqual(get(store.voiceRoster), { v1: ['P1', 'P2'] }, 'the room lists who is in it, by peer id');
  assert.deepEqual(voiceAsked(), ['v1'], 'only the voice room is asked: not the text channel, not the heading');
});

test('a join or a leave shows on the next read: the roster follows who is in the room', async () => {
  reset();
  rosters.v1 = ['P1'];
  await store.loadVoiceRoster();
  assert.deepEqual(get(store.voiceRoster).v1, ['P1']);
  rosters.v1 = ['P1', 'ME'];
  await store.loadVoiceRoster();
  assert.deepEqual(get(store.voiceRoster).v1, ['P1', 'ME'], 'a newcomer comes in');
  rosters.v1 = ['ME'];
  await store.loadVoiceRoster();
  assert.deepEqual(get(store.voiceRoster).v1, ['ME'], 'a leaver goes out');
});

test('a room whose roster cannot be read keeps no entry and shows no red error', async () => {
  reset();
  rosters.v1 = 'broken';
  await store.loadChannels();
  await settle();
  assert.ok(!('v1' in get(store.voiceRoster)), 'no entry: the row falls back to the list\'s own members');
  assert.equal(get(store.chatError), '', 'an unread roster is not an error of the chat');
});

// the row and the column are the screens that show the roster; the store alone is not enough
const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

test('a voice row shows the roster of a room it is not in', () => {
  const row = src('features/chat/ChannelRow.svelte');
  assert.match(row, /import \{[^}]*\bvoiceRoster\b[^}]*\} from '\.\.\/\.\.\/stores\/chats\.js'/, 'the row reads the roster store');
  assert.match(row, /\$voiceRoster\[ch\.id\]/, 'the members of a room I am not in come from the roster');
});

test('the column reads the roster again when I enter or leave a room', () => {
  const bar = src('features/chat/ChannelBar.svelte');
  assert.match(bar, /\$:[^\n]*inRoom[^\n]*loadVoiceRoster\(\)/, 'a change of my room reads the roster again');
});

test('the desktop app binds the roster to the frontend (Go, Wails bindings)', () => {
  const app = readFileSync(new URL('../../app_spaces.go', import.meta.url), 'utf8');
  assert.match(app, /func \(a \*App\) ChatVoiceRoster\(ref api\.ChatRef, channel string\) \(\[\]api\.VoiceMemberDTO, error\)/);
  const js = readFileSync(new URL('../wailsjs/go/main/App.js', import.meta.url), 'utf8');
  assert.match(js, /export function ChatVoiceRoster\(/);
  const dts = readFileSync(new URL('../wailsjs/go/main/App.d.ts', import.meta.url), 'utf8');
  assert.match(dts, /ChatVoiceRoster\(/);
});
