import { callBus, dispatchGroupEvent } from '../callevents.js';
import { writable, derived, get } from 'svelte/store';
import { callService, callState } from '../services/call.service.js';
import { InviteToCall, GetContacts, EndGroupCall, GetCallRoster } from '@wailsjs/go/main/App';
import { EventsOn } from '@wailsjs/runtime/runtime';
import { answeredElsewhere } from '../callelsewhere.js';
import { loadPeerDirectory } from './peers.store.js';
import { followCallPeople } from './callnodes.js';
import { tr } from '../i18n/index.js';
import { contactName } from '../labels.js';
import { callErrorMessage } from '../call-errors.js';
import { offers } from '../platform.js';
import { hostRings, followHost } from '../phonecall.js';
import { App } from '../api.js';
import { reduceWhisperers } from '../whisper.js';
import { reduceRolls, dropRoll, showFor, validSides } from '../dice.js';
import { avatarEvent } from './avatarlive.js';
import { doorReduce, newDoor, dropKnocker, isDoorCall, knockWaitLeft, ADMITTED_SHOW_MS } from '../door.js';

/** What the call is about, for headers and the mini player: { alias, avatar, peerId, chatId } */
export const peerInfo = writable({ alias: '', avatar: '', peerId: '', chatId: '' });
export const incomingCall = writable(null);
export const callDuration = writable(0);
/** Whether the full call stage is shown in the chat (vs. only the mini player). */
export const stageExpanded = writable(true);

/** The room's switches of the call events (CALL-EVENTS-1): name -> on, as far as the node told; and the throw one. */
export const roomSwitches = writable({});
export const throwsAllowed = writable(true);

/** The rolls of fair dice drawn now (dice.js): at most two. */
export const diceRolls = writable([]);
const diceTimers = new Map();

/** The door of the voice room this node is at (MSG-KNOCK-1): see lib/door.js. null when there is none. */
export const roomDoor = writable(null);

/** The call peers whispering to this node now (vwhisper.md §7.2): a marker on their avatars, set by the node only. */
export const whisperers = writable([]);

export const isCallActive = derived(callState, ($s) => $s.inCall || $s.connecting);
/** Why the last call ended on its own (the other side hung up, nobody answered): a short note. */
export const callEnded = writable('');

/** The i18n key of what the caller is waiting for: the invitation's state until the call connects. */
export function waitingKey(s) {
    const st = s && s.invite && s.invite.state;
    return st && !s.inCall ? 'call.invite.' + st : 'call.connecting';
}

export const callStatus = derived(callState, ($s) => {
    if ($s.inCall) return 'active';
    if ($s.connecting) return 'connecting';
    if ($s.error) return 'failed';
    return 'idle';
});

export const callError = derived(callState, ($s) => $s.error);

export const callControls = derived(callState, ($s) => ({
    isMuted: $s.isMicMuted,
    isDeafened: $s.isDeafened,
    isVideoOn: $s.isCameraOn,
    isScreenSharing: $s.isScreenSharing,
}));

let timerInterval = null;
let eventsReady = false;

// --- a direct call ends with the other side -------------------------------------------------
// The core keeps a room open while anybody is in it: in a call between two people, the one left
// behind would sit alone in it, and the other's next call would not even ring (it comes as an
// invitation to a new room while this one still counts as "in a call"). So a direct call ends
// here when the other person leaves, and when nobody comes at all.
const NO_ANSWER_MS = 60_000; // the caller waits this long for the other side to join
const GONE_MS = 10_000; // who accepted waits this long for a caller who already hung up
let directRole = ''; // 'caller' | 'callee' while in a direct call
let peak = 0; // the most members seen in the current call
let aloneTimer = null;

function endedBy(key) {
    callEnded.set(tr(key));
    setTimeout(() => callEnded.update((v) => (v === tr(key) ? '' : v)), 6000);
}

let ending = false;
async function endDirect(key) {
    clearTimeout(aloneTimer);
    aloneTimer = null;
    if (ending || !(get(callState).inCall || get(callState).connecting)) return;
    ending = true;
    try {
        await endCall();
        endedBy(key);
    } finally {
        ending = false;
    }
}

callState.subscribe(($s) => {
    const direct = (get(peerInfo).chatId || '').startsWith('d:');
    if (!($s.inCall || $s.connecting) || !direct || !directRole) {
        if (!($s.inCall || $s.connecting)) { peak = 0; directRole = ''; }
        clearTimeout(aloneTimer);
        aloneTimer = null;
        return;
    }
    const n = ($s.members || []).length;
    if (n > peak) peak = n;
    if (peak >= 2 && n <= 1 && $s.inCall) {
        // the other person left (or their app went away and the room timed them out)
        setTimeout(() => endDirect('call.notice.otherLeft'), 0);
        return;
    }
    if (n <= 1 && !aloneTimer && $s.inCall) {
        const wait = directRole === 'caller' ? NO_ANSWER_MS : GONE_MS;
        aloneTimer = setTimeout(() => {
            aloneTimer = null;
            if ((get(callState).members || []).length <= 1) endDirect(directRole === 'caller' ? 'call.notice.noAnswer' : 'call.notice.alreadyEnded');
        }, wait);
    } else if (n >= 2 && aloneTimer) {
        clearTimeout(aloneTimer);
        aloneTimer = null;
    }
});

callState.subscribe(($s) => {
    if ($s.inCall && !timerInterval) {
        callDuration.set(0);
        timerInterval = setInterval(() => callDuration.update((n) => n + 1), 1000);
    } else if (!$s.inCall && timerInterval) {
        clearInterval(timerInterval);
        timerInterval = null;
    }
});

export function formatDuration(seconds) {
    const h = Math.floor(seconds / 3600);
    const m = Math.floor((seconds % 3600) / 60).toString().padStart(2, '0');
    const s = (seconds % 60).toString().padStart(2, '0');
    return h ? `${h}:${m}:${s}` : `${m}:${s}`;
}

function errMessage(err) {
    return callErrorMessage(err, tr);
}

// --- ringtone: two soft tones, generated so no audio asset is needed -------------------------
let ring = null;
function startRingtone() {
    stopRingtone();
    try {
        const ctx = callService.ensureAudioContext();
        const gain = ctx.createGain();
        gain.gain.value = 0;
        gain.connect(ctx.destination);
        const osc = [ctx.createOscillator(), ctx.createOscillator()];
        osc[0].frequency.value = 523.25;
        osc[1].frequency.value = 659.25;
        osc.forEach((o) => { o.type = 'sine'; o.connect(gain); o.start(); });
        let on = false;
        const timer = setInterval(() => {
            on = !on;
            gain.gain.setTargetAtTime(on ? 0.06 : 0, ctx.currentTime, 0.05);
        }, 700);
        ring = { osc, gain, timer };
    } catch (_) { /* audio unavailable */ }
}

// a call nobody answers stops ringing after a while (the caller gave up, or hung up before we answered)
const RING_MS = 45_000;
let ringTimer = null;
function ringUntilAnswered(callId) {
    clearTimeout(ringTimer);
    ringTimer = setTimeout(() => {
        if (get(incomingCall)?.callId !== callId) return;
        declineIncomingCall();
        endedBy('call.notice.missed');
    }, RING_MS);
}

function stopRingtone() {
    clearTimeout(ringTimer);
    if (!ring) return;
    clearInterval(ring.timer);
    ring.osc.forEach((o) => { try { o.stop(); } catch (_) { /* stopped */ } });
    ring.gain.disconnect();
    ring = null;
}

const elsewhere = answeredElsewhere();

export function initCallEvents() {
    if (eventsReady) return;
    eventsReady = true;
    callService.ensureEvents();
    followCallPeople(callState, () => GetCallRoster());
    try {
        // the invitation we sent moved on: a relay took it, the other side confirmed it, or it expired
        EventsOn('message:state', (ev) => {
            const inv = get(callState).invite;
            if (!ev || !inv || inv.id !== ev.id) return;
            // a state never goes back (a retry can be reported after the confirmation)
            const reached = { keys: 1, offline: 1, relayed: 2, sent: 3, delivered: 4, read: 5, expired: 6 };
            if ((reached[ev.state] || 0) < (reached[inv.state] || 0)) return;
            callState.update((s) => ({ ...s, invite: { ...inv, state: ev.state } }));
        });
        EventsOn('call:incoming', async (ev) => {
            if (!ev || hostRings(globalThis.window)) return;
            const st = get(callState);
            if (st.inCall || st.connecting) {
                const info = get(peerInfo);
                // the same person calling again: they hung up and this call is stale
                if ((info.chatId || '').startsWith('d:') && info.peerId === ev.from) await endCall();
                // anybody else rings as a second call; answering it ends this one
            }
            let alias = '';
            try {
                const contacts = (await GetContacts()) || [];
                alias = contactName(contacts.find((c) => c.peer_id === ev.from)?.alias, tr);
            } catch (_) { /* contacts unavailable */ }
            if (elsewhere.has(ev.callId)) return;
            incomingCall.set({
                callId: ev.callId,
                coordinator: ev.coordinator,
                from: ev.from,
                alias: alias || String(ev.from || '').slice(0, 12),
                timestamp: ev.timestamp,
            });
            startRingtone();
            ringUntilAnswered(ev.callId);
        });
        // another device of the account answered or refused it: stop ringing, say nothing to the caller
        EventsOn('call:elsewhere', (ev) => {
            if (!ev) return;
            elsewhere.add(ev.callId);
            // answered here too late: the caller went on with the other device
            const st = get(callState);
            if (st.callId === ev.callId && (st.inCall || st.connecting)) endCall();
            if (get(incomingCall)?.callId !== ev.callId) return;
            stopRingtone();
            incomingCall.set(null);
            endedBy('call.notice.elsewhere');
        });
        // on the phone the host rings and the user answers there: the page takes the call up
        if (hostRings(globalThis.window)) {
            followHost({
                host: window.__efandroid.call,
                on: EventsOn,
                accept: (ring) => {
                    incomingCall.set({ callId: ring.callId, coordinator: ring.coordinator, from: ring.from, alias: ring.name || '' });
                    return acceptIncomingCall(false);
                },
                end: () => endCall(),
            });
        }
        // the ephemeral events of the call (CALL-EVENTS-1): the ones of this room enter the one bus the
        // effects subscribe to; the throw is drawn only by a screen that is in the call
        EventsOn('group:event', (ev) => {
            if (ev && ev.kind === 'avatar') { avatarEvent(ev); return; }
            if (!ev || !inThisRoom(ev)) return;
            if ((ev.kind === 'callthrow' || ev.kind === 'callscrawl' || ev.kind === 'calldanmaku' || ev.kind === 'callwhisper') && !get(callState).inCall) return;
            if ((ev.kind === 'callthrow' || ev.kind === 'callscrawl' || ev.kind === 'calldanmaku' || ev.kind === 'calldice' || ev.kind === 'callwhisper') && !get(callState).inCall) return;
            if (ev.kind === 'calldoor' && !(get(callState).inCall || get(callState).connecting)) return;
            dispatchGroupEvent(ev);
        });
    } catch (err) {
        console.warn('Call events unavailable:', err);
    }
}

/** group/room of a call event is the one shown on this screen */
function inThisRoom(ev) {
    const info = get(peerInfo);
    return (info.chatId || '').startsWith('g:') && ev.groupId === info.chatId.slice(2) && (ev.room || '') === (info.room || '');
}

// a roll follows the bus: a card is drawn until its time is up
callBus.on('dice', (e) => {
    diceRolls.update((list) => reduceRolls(list, e.dice));
    const card = get(diceRolls).find((x) => x.roll === e.dice.roll);
    if (!card) return;
    clearTimeout(diceTimers.get(card.roll));
    diceTimers.set(card.roll, setTimeout(() => { diceTimers.delete(card.roll); diceRolls.update((l) => dropRoll(l, card.roll)); }, showFor(card)));
});

/** Takes the rolls off the screen (the call ended, or the person closed one). */
export function clearDice(roll) {
    if (roll) {
        clearTimeout(diceTimers.get(roll));
        diceTimers.delete(roll);
        diceRolls.update((l) => dropRoll(l, roll));
        return;
    }
    diceTimers.forEach(clearTimeout);
    diceTimers.clear();
    diceRolls.set([]);
}

// the room's switches follow the bus
callBus.on('cfg', (e) => {
    roomSwitches.update((cur) => ({ ...cur, ...e.switches }));
    if ('throw' in e.switches) throwsAllowed.set(e.switches.throw !== false);
});

// a whisper to this node: the avatar of the whisperer carries the marker until it ends
callBus.on('whisper', (e) => whisperers.update((cur) => reduceWhisperers(cur, e)));

// the door follows the bus; an admitted knocker sees "let in" for a moment, then the scene goes
let admittedTimer = null;
callBus.on('door', (e) => {
    roomDoor.update((cur) => doorReduce(cur, e));
    if (e.phase === 'admitted') {
        clearTimeout(admittedTimer);
        admittedTimer = setTimeout(() => roomDoor.update((d) => (d && d.status === 'admitted' ? { ...d, status: 'idle' } : d)), ADMITTED_SHOW_MS);
    }
});

/** Forgets who whispered (the call ended or was left). */
export function resetWhisperers() {
    whisperers.set([]);
}

/** Resets the door (the call ended or was left). */
export function resetRoomDoor() {
    clearTimeout(admittedTimer);
    roomDoor.set(null);
}

/** Loads the knocks that wait at the door already (an opener who joined after they came). */
async function loadDoorWaiting(group, room) {
    try {
        const list = (await App.DoorWaiting(group, room)) || [];
        for (const k of list.slice(-16)) {
            if (k && k.from) roomDoor.update((cur) => doorReduce(cur, { phase: 'knock', group, room, callId: cur?.callId || '', from: k.from }, (k.at || 0) * 1000 || Date.now()));
        }
    } catch (_) { /* not an opener, or an older core */ }
}

/** Starts the call of a closed room (its door): the starter opens the door to the others. */
export async function startDoorRoom({ groupId, room, alias, chatId }) {
    const c = await App.StartDoorRoomCall(groupId, room);
    return startCall({ alias, callId: c.callId, coordinator: c.coordinator, chatId, room, opener: true }, false);
}

/** The opener lets the knocker in. */
export async function admitDoorKnock(node) {
    const d = get(roomDoor);
    if (!d) return;
    try {
        await App.DoorAdmit(d.group, d.room, node);
    } catch (err) {
        // a full room (64 seats) is said out loud; anything else is a knock that is gone or was answered by somebody else
        if (/full/i.test(String(err && err.message ? err.message : err))) {
            roomDoor.update((cur) => (cur ? { ...cur, full: true } : cur));
            return;
        }
    }
    roomDoor.update((cur) => (cur ? { ...cur, pending: dropKnocker(cur.pending, node) } : cur));
}

/** "Not now": the knock leaves this screen's list. The knocker is not told anything. */
export async function dismissDoorKnock(node) {
    const d = get(roomDoor);
    if (!d) return;
    roomDoor.update((cur) => (cur ? { ...cur, pending: dropKnocker(cur.pending, node) } : cur));
    try { await App.DoorDismiss(d.group, d.room, node); } catch (_) { /* nothing to undo */ }
}

/** Knocks again, once the limit of one knock in twenty seconds allows it: joins the door call anew. */
export async function knockDoorAgain() {
    const d = get(roomDoor);
    if (!d || !d.peer || knockWaitLeft(d) > 0) return false;
    await callService.leaveCall();
    return startCall(d.peer, false);
}

/** The knocker leaves the door: the knock is taken back and the stage closes. */
export async function closeRoomDoor() {
    const d = get(roomDoor);
    resetRoomDoor();
    resetWhisperers();
    if (d && d.callId) {
        try { await App.DoorKnockCancel(d.callId); } catch (_) { /* already gone */ }
    }
    await callService.leaveCall();
    callState.update((s) => ({ ...s, error: null }));
}

/** The peer speaking now (never this one), or '' when nobody is. */
export function speakerOf(state) {
    const speaking = state.speaking || {};
    return Object.keys(speaking).find((p) => speaking[p] && p !== state.self) || '';
}

function throwProblem(err) {
    const raw = (err && (err.message || String(err))) || '';
    if (/throws are off/i.test(raw)) return tr('call.throw.off');
    if (/too many throws/i.test(raw)) return tr('call.throw.slow');
    if (/no right/i.test(raw)) return tr('call.throw.adminOnly');
    if (/not in a call/i.test(raw)) return tr('call.err.notInCall');
    return tr('call.err.failed');
}

/** Throws a projectile at the avatar of whoever is speaking now (MSG-FUN-7). Returns a notice key
 *  text, or '' when it went to the room. Nobody speaking means no throw, not a throw into the void. */
export async function throwAtSpeaker(kind) {
    const s = get(callState);
    const info = get(peerInfo);
    if (!s.inCall || !(info.chatId || '').startsWith('g:') || !info.room) return tr('call.throw.roomOnly');
    if (!get(throwsAllowed)) return tr('call.throw.off');
    const target = speakerOf(s);
    if (!target) return tr('call.throw.noSpeaker');
    try {
        await App.ThrowRoomReaction(info.chatId.slice(2), info.room, s.callId, target, kind);
        return '';
    } catch (err) {
        return throwProblem(err);
    }
}

/** Sends one segment of a scrawl over the stream (points: [{t, x, y}] in the video frame). Returns a notice text
 *  when it did not go, or ''. */
export async function sendScrawl(width, points) {
    const s = get(callState);
    const info = get(peerInfo);
    if (!s.inCall || !(info.chatId || '').startsWith('g:') || !info.room) return '';
    if (get(roomSwitches).scrawl === false) return tr('call.ov.offInRoom');
    try {
        await App.SendRoomScrawl(info.chatId.slice(2), info.room, s.callId, width, points);
        return '';
    } catch (err) {
        return overlayProblem(err);
    }
}

/** Sends a running comment over the stream. Returns a notice text when it did not go, or ''. */
export async function sendComment(text, tone) {
    const s = get(callState);
    const info = get(peerInfo);
    if (!s.inCall || !(info.chatId || '').startsWith('g:') || !info.room) return tr('call.ov.noStream');
    if (get(roomSwitches).danmaku === false) return tr('call.ov.offInRoom');
    try {
        await App.SendRoomDanmaku(info.chatId.slice(2), info.room, s.callId, text, tone || '');
        return '';
    } catch (err) {
        return overlayProblem(err);
    }
}

/** Opens a fair roll of a die (4, 6, 8, 10, 12, 20) or the coin (2). Returns a notice text when it did not go, or ''. */
export async function rollDice(sides) {
    const s = get(callState);
    const info = get(peerInfo);
    if (!s.inCall || !(info.chatId || '').startsWith('g:') || !info.room) return tr('dice.noCall');
    if (get(roomSwitches).dice === false) return tr('dice.off');
    if (!validSides(sides)) return '';
    try {
        await App.RollDice(info.chatId.slice(2), info.room, s.callId, sides);
        return '';
    } catch (err) {
        return overlayProblem(err);
    }
}

/** Whether this device takes part in the rolls of others (off: it only watches). */
export const diceTakesPart = writable(true);
export async function setDiceParticipation(on) {
    try {
        await App.SetDiceParticipation(!!on);
        diceTakesPart.set(!!on);
        return '';
    } catch (err) {
        return overlayProblem(err);
    }
}

/** Turns one kind of call events (throw, scrawl, danmaku, dice) on or off for the room: the room's moderator only. */
export async function setRoomSwitch(name, allowed) {
    const info = get(peerInfo);
    if (!(info.chatId || '').startsWith('g:') || !info.room) return tr('call.throw.roomOnly');
    try {
        await App.SetRoomSwitch(info.chatId.slice(2), info.room, name, !!allowed);
        roomSwitches.update((cur) => ({ ...cur, [name]: !!allowed }));
        if (name === 'throw') throwsAllowed.set(!!allowed);
        return '';
    } catch (err) {
        return overlayProblem(err);
    }
}

// the core's own words (Russian, from the node) are shown as they are; others give the generic line
function overlayProblem(err) {
    const raw = (err && (err.message || String(err))) || '';
    return err?.code || /[а-яё]/i.test(raw) ? raw : tr('call.err.failed');
}

/** Turns the room's throws on or off (the room's moderator only; the core refuses others). Returns
 *  a notice text, or '' when the setting changed. */
export async function setThrows(allowed) {
    const info = get(peerInfo);
    if (!(info.chatId || '').startsWith('g:') || !info.room) return tr('call.throw.roomOnly');
    try {
        await App.SetRoomThrows(info.chatId.slice(2), info.room, !!allowed);
        throwsAllowed.set(!!allowed);
        return '';
    } catch (err) {
        return throwProblem(err);
    }
}

/** A call somebody else started (a group call): rings like a direct one. */
export function ringIncoming({ callId, coordinator, from, alias, chatId }) {
    if (!offers('groupCall')) return; // a group call cannot be answered here
    if (get(incomingCall)) return;
    incomingCall.set({ callId, coordinator, from, alias, chatId, timestamp: Date.now() });
    startRingtone();
    ringUntilAnswered(callId);
}

// The group call we are in is announced to the group every 45 s (and once on joining), so members
// who were offline or missed the start see that it is going and join it instead of starting another.
const GROUP_ALIVE_MS = 45_000;
let joinCoordinator = '';
let aliveTimer = null;
let announcedCall = '';

// A keep-alive released by its timer just after the last member closed the room must not announce
// the closed call again: the node keeps a tombstone for the same 150 s, and the store keeps its own
// or the one who closed the room shows it in the live row with only itself in it.
const ROOM_CLOSED_MS = 150_000;
const roomsClosed = new Map(); // chatId + callId -> when it was closed

function roomKey(chatId, callId) {
    return chatId + '\u0000' + callId;
}

function roomJustClosed(chatId, callId) {
    const at = roomsClosed.get(roomKey(chatId, callId));
    if (!at) return false;
    if (Date.now() - at >= ROOM_CLOSED_MS) {
        roomsClosed.delete(roomKey(chatId, callId));
        return false;
    }
    return true;
}

function markRoomClosed(chatId, callId) {
    if (!chatId || !callId) return;
    roomsClosed.set(roomKey(chatId, callId), Date.now());
    if (roomsClosed.size > 32) roomsClosed.delete(roomsClosed.keys().next().value); // bounded
}

function announceGroupCall() {
    const st = get(callState);
    const chat = get(peerInfo).chatId || '';
    const coordinator = st.coordinator || joinCoordinator;
    if (!chat.startsWith('g:') || !st.callId || !coordinator || !(st.inCall || st.connecting)) return;
    if (roomJustClosed(chat, st.callId)) return;
    const room = get(peerInfo).room || '';
    const keep = room ? App.KeepRoomCallAlive(chat.slice(2), room, st.callId, coordinator) : App.KeepGroupCallAlive(chat.slice(2), st.callId, coordinator);
    keep.catch(() => { /* offline: the next tick retries */ });
}

callState.subscribe((st) => {
    const inGroupCall = (st.inCall || st.connecting) && (get(peerInfo).chatId || '').startsWith('g:');
    if (inGroupCall && !aliveTimer) aliveTimer = setInterval(announceGroupCall, GROUP_ALIVE_MS);
    if (!inGroupCall && aliveTimer) { clearInterval(aliveTimer); aliveTimer = null; }
    if (st.inCall && st.callId && st.callId !== announcedCall) { announcedCall = st.callId; announceGroupCall(); }
    if (!st.inCall && !st.connecting) announcedCall = '';
});

/**
 * Two members who press "call" at the same moment each start a call. Whoever is still alone in
 * theirs moves to the other one, and the lower call ID wins, so everybody ends up in one call.
 */
export async function convergeGroupCall(chatId, callId, coordinator) {
    const st = get(callState);
    if (!(st.inCall || st.connecting) || get(peerInfo).chatId !== chatId || get(peerInfo).room || !st.callId || st.callId === callId) return;
    if ((st.members || []).length > 1 || callId > st.callId) return;
    const info = get(peerInfo);
    const video = st.isCameraOn;
    const mine = st.callId;
    try { await EndGroupCall(chatId.slice(2), mine); } catch (_) { /* best effort */ }
    // what is off now stays off in the other half: nobody is made heard by the merge
    const { isMicMuted: muted, isDeafened: deaf } = get(callState);
    await callService.leaveCall();
    await startCall({ alias: info.alias, callId, coordinator, chatId }, video, { muted, deaf });
}

export async function startCall(peer, withVideo = false, sound = null) {
    if (get(callState).inCall || get(callState).connecting) return false;
    joinCoordinator = peer.coordinator || '';
    peerInfo.set({ alias: peer.alias || '', avatar: peer.avatar || '', peerId: peer.peerId || '', chatId: peer.chatId || '', room: peer.room || '' });
    directRole = peer.pubKey ? 'caller' : '';
    callEnded.set('');
    stageExpanded.set(true);
    resumeAudioContext();
    loadPeerDirectory();
    try {
        let callId = peer.callId || peer.groupId || '';
        let coordinator = peer.coordinator || '';
        if (peer.pubKey) {
            const invite = await InviteToCall(peer.pubKey);
            callId = invite.callId;
            coordinator = invite.coordinator;
            callState.update((s) => ({ ...s, invite: { id: invite.messageId || '', state: invite.state || '' } }));
        }
        if (!callId) throw new Error(tr('call.err.nothing'));
        // a door call: who did not start it knocks, the node does that on joining and tells with events
        const door = isDoorCall(callId) ? newDoor({ group: (peer.chatId || '').slice(2), room: peer.room || '', callId, peer: peer.opener ? null : { ...peer, opener: false } }) : null;
        roomDoor.set(door);
        await callService.joinCall(callId, coordinator, sound);
        if (withVideo) await callService.startCamera();
        if (door) loadDoorWaiting(door.group, door.room);
        return true;
    } catch (err) {
        callState.update((s) => ({ ...s, error: errMessage(err) }));
        return false;
    }
}

export async function acceptIncomingCall(withVideo = false) {
    const inv = get(incomingCall);
    if (!inv) return false;
    stopRingtone();
    incomingCall.set(null);
    if (get(callState).inCall || get(callState).connecting) await endCall(); // a second call: this one ends
    peerInfo.set({ alias: inv.alias, avatar: '', peerId: inv.from, chatId: inv.chatId || 'd:' + inv.from });
    directRole = inv.chatId && !inv.chatId.startsWith('d:') ? '' : 'callee';
    callEnded.set('');
    joinCoordinator = inv.coordinator || '';
    stageExpanded.set(true);
    resumeAudioContext();
    loadPeerDirectory();
    try {
        await callService.joinCall(inv.callId, inv.coordinator);
        if (withVideo) await callService.startCamera();
        return true;
    } catch (err) {
        callState.update((s) => ({ ...s, error: errMessage(err) }));
        return false;
    }
}

/** The "decline" button: the ring goes away here, and the core refuses the caller and tells the other devices. */
export function refuseIncomingCall() {
    const callId = get(incomingCall)?.callId;
    declineIncomingCall();
    if (callId) App.DeclineCall(callId)?.catch?.(() => { /* the call is over */ });
}

export function declineIncomingCall() {
    stopRingtone();
    incomingCall.set(null);
}

export async function endCall() {
    // the last person to leave a group call ends it for the group (stops it ringing, removes "join")
    const st = get(callState);
    const chat = get(peerInfo).chatId || '';
    // leaving a voice room that others stay in: they are told, the room's call goes on
    const roomLeft = get(peerInfo).room || '';
    if (chat.startsWith('g:') && roomLeft && st.callId && (st.inCall || st.connecting) && st.members.length > 1) {
        try { await App.LeaveRoomCall(chat.slice(2), roomLeft, st.callId); } catch (_) { /* best effort */ }
    }
    if (chat.startsWith('g:') && st.callId && (st.inCall || st.connecting) && st.members.length <= 1) {
        const room = get(peerInfo).room || '';
        // a timer that is already out must not announce the call after it is closed (the node knows it too)
        markRoomClosed(chat, st.callId);
        try {
            if (room) await App.EndRoomCall(chat.slice(2), room, st.callId);
            else await EndGroupCall(chat.slice(2), st.callId);
        } catch (_) { /* the group may be gone */ }
    }
    await callService.leaveCall();
    forgetRoom();
    callState.update((s) => ({ ...s, error: null }));
}

/** What the window holds of the room it was in: its door, its whisperers, its switches, its dice. */
export function forgetRoom() {
    resetRoomDoor();
    resetWhisperers();
    roomSwitches.set({});
    throwsAllowed.set(true);
    clearDice();
}

export function toggleMute() {
    resumeAudioContext();
    callService.toggleMic();
}

export function toggleDeafen() {
    resumeAudioContext();
    callService.toggleDeafen();
}

export async function toggleVideo() {
    resumeAudioContext();
    await callService.toggleCamera();
}

export async function toggleScreenShare() {
    resumeAudioContext();
    await callService.toggleScreenShare(get(callState).selectedQualityId);
}

// Browsers only start audio from a user gesture; every call control routes through here.
export function resumeAudioContext() {
    return callService.ensureAudioContext();
}

export function getAudioContext() {
    return callService.audioCtx;
}

export async function panicClear() {
    declineIncomingCall();
    callDuration.set(0);
    await callService.leaveCall();
    callState.update((s) => ({ ...s, error: null }));
}
