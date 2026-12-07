// The stage of the voice room this screen is in (STAGE-UI-1): what the node says of it, the person's own hand, and the actions.
//
// The node is the source of truth: every event of the stage (the bus of callevents.js) only makes the screen ask it again, so a lost
// or reordered event cannot leave a wrong picture; a slow poll covers the rest. Nothing here decides who is heard.

import { writable, get } from 'svelte/store';
import { App } from '../api.js';
import { callBus } from '../callevents.js';
import { callService, callState } from '../services/call.service.js';
import { peerInfo } from './call.store.js';
import { tr } from '../i18n/index.js';
import { stageOn, youKey } from '../stage.js';

/** What the node says of the stage (StageDTO), or null: no room call, or nothing known. */
export const stageView = writable(null);
/** The person's own hand is up. */
export const handUp = writable(false);
/** The line the node's word to this person is shown as ("You have the word"), for a few seconds. */
export const stageNote = writable('');

const POLL_MS = 5000;
const NOTE_MS = 4000;
let poll = null;
let noteTimer = null;
let queued = false;

/** group / room / call of the voice room this screen is in, or null. */
function roomCall() {
  const info = get(peerInfo);
  const s = get(callState);
  if (!s.inCall || !s.callId || !(info.chatId || '').startsWith('g:') || !info.room) return null;
  return { group: info.chatId.slice(2), room: info.room, callId: s.callId };
}

/** Asks the node for the stage and shows it. */
export async function refreshStage() {
  const rc = roomCall();
  if (!rc) {
    stageView.set(null);
    handUp.set(false);
    return;
  }
  try {
    const v = await App.StageInfo(rc.group, rc.room);
    stageView.set(v && typeof v === 'object' ? v : null);
    if (!v || !stageOn(v) || v.speaker) handUp.set(false); // the word was given, or the stage ended: the hand is down
  } catch (_) {
    stageView.set(null); // a node without the stage: the call is as it was
  }
}

function soon() {
  if (queued) return;
  queued = true;
  setTimeout(() => { queued = false; refreshStage(); }, 0);
}

callBus.on('stage', soon);
callBus.on('hand', soon);
callBus.on('cfg', soon);
callBus.on('you', (e) => {
  const key = youKey(e.phase);
  if (key) {
    stageNote.set(tr(key));
    clearTimeout(noteTimer);
    noteTimer = setTimeout(() => stageNote.set(''), NOTE_MS);
  }
  soon();
});

// while the person is in a voice room's call the screen asks now and then; out of it nothing is kept
callState.subscribe((s) => {
  const here = !!(s.inCall && s.callId);
  if (here && !poll) {
    poll = setInterval(refreshStage, POLL_MS);
    refreshStage();
  } else if (!here && poll) {
    clearInterval(poll);
    poll = null;
    stageView.set(null);
    handUp.set(false);
    stageNote.set('');
  }
});
peerInfo.subscribe(() => { if (poll) soon(); });

// the core's own words (Russian, from the node) are shown as they are; others give the generic line
function problem(err) {
  const raw = (err && (err.message || String(err))) || '';
  return err?.code || /[а-яё]/i.test(raw) ? raw : tr('call.stage.failed');
}

async function act(fn) {
  const rc = roomCall();
  if (!rc) return tr('call.stage.roomOnly');
  try {
    await fn(rc);
    soon();
    return '';
  } catch (err) {
    return problem(err);
  }
}

/** A listener raises or lowers a hand. Returns a notice, or '' when it went. */
export async function raiseHand(up) {
  const note = await act((rc) => App.StageHand(rc.group, rc.room, rc.callId, !!up));
  if (!note) handUp.set(!!up);
  return note;
}

/** A host gives the word to a member of the call (the call's own name of it). */
export const giveWord = (peer) => act((rc) => App.StageGive(rc.group, rc.room, rc.callId, peer));
/** A host takes the word back. */
export const takeWord = (peer) => act((rc) => App.StageTake(rc.group, rc.room, rc.callId, peer));
/** A host starts or ends the stage. */
export const setStage = (on) => act((rc) => App.StageSetMode(rc.group, rc.room, rc.callId, !!on));
/** A host asks the room to remove a member that cannot be on the stage: the removal of a member of the call (services.md §9). */
export function removeMember(peer) {
  return callService.reportPeer(peer, 'cannot join the stage');
}
