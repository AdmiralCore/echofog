// A part of the call service (call.service.js).
import { get } from 'svelte/store';
import { tr } from '../i18n/index.js';
import { log, errAttrs } from '../uilog.js';
import { callState, app, short } from './call-state.js';
import { on as EventsOn } from '../api.js';
import { rememberCallPeople } from '../stores/callnodes.js';

export const AUTO_WATCH_CAMERAS = 3;

// The CallEvents part of CallService: its methods are copied onto the service (call.service.js).
export class CallEvents {
  // --- events from the Go core -----------------------------------------------------------

  ensureEvents() {
    if (this.eventsReady || !window.runtime) return;
    this.eventsReady = true;
    EventsOn('call:media_slot', (ev) => this.onSlot(ev));
    // the core notices a broken loopback first, often long before the page does
    EventsOn('call:media_link', ({ up } = {}) => (up ? this.linkUp() : this.link?.lost()));
    EventsOn('call:roster', (r) => this.applyRoster(r));
    // the host: the window went behind others, or the camera cannot be kept: the call goes on without a picture
    EventsOn('call:camera_off', () => { if (get(callState).isCameraOn) this.stopCamera(); });
    EventsOn('call:camera_denied', () => callState.update((s) => ({ ...s, cameraProblem: 'denied' })));
    // the phone lost events: the roster and the slots as the core holds them now
    EventsOn('call:resync', ({ roster, slots } = {}) => {
      if (!this.pc) return;
      this.applyRoster(roster);
      (slots || []).forEach((ev) => this.onSlot(ev));
    });
    EventsOn('call:stream_announced', (st) => this.onStreamAnnounced(st));
    EventsOn('call:stream_closed', ({ streamId }) => { log.info('call', 'stream closed', { streamId }); this.onStreamClosed(streamId); });
    EventsOn('call:active_speaker', ({ speaker, speaking }) => {
      // network VAD is a fallback for peers whose audio we do not play (e.g. deafened)
      if (!get(callState).isDeafened) return;
      callState.update((s) => ({ ...s, speaking: { ...s.speaking, [speaker]: speaking || undefined } }));
    });
    EventsOn('screen:native_ended', ({ streamId, reason } = {}) => {
      if (!streamId || get(callState).screenStreamId !== streamId) return;
      log.warn('screen', "the app's own screen capture ended by itself", { streamId, reason });
      this.stopScreenShare().then(() => this.notify(/monitor/.test(reason || '') ? tr('call.notice.sharedMonitorGone') : /closed/.test(reason || '') ? tr('call.notice.sharedWindowClosed') : tr('call.notice.nativeEnded')));
    });
    EventsOn('screen:native_minimized', ({ streamId, minimized } = {}) => {
      if (!streamId || get(callState).screenStreamId !== streamId) return;
      this.notify(minimized ? tr('call.notice.sharedWindowMinimized') : tr('call.notice.sharedWindowShown'));
    });
    EventsOn('call:kicked', () => {
      log.warn('call', 'removed from the call by the room');
      this.leaveCall().then(() => this.notify(tr('call.notice.removed')));
    });
  }

  async syncFromCore() {
    try {
      const [roster, slots] = await Promise.all([app().GetCallRoster?.(), app().GetCallSlots?.()]);
      if (roster) this.applyRoster(roster);
      (slots || []).forEach((ev) => this.onSlot(ev));
    } catch (e) { log.warn('call', 'could not read the roster and slots from the core', errAttrs(e)); }
  }

  applyRoster(r) {
    if (!r || !r.callId) return;
    const before = get(callState).members.length;
    const after = (r.members || []).length;
    if (before !== after) log.info('call', 'members changed', { from: before, to: after, coordinator: short(r.coordinator) });
    rememberCallPeople(r.people, r.unknown);
    callState.update((s) => ({ ...s, self: r.self || s.self, coordinator: r.coordinator, members: r.members || [] }));
  }

  onSlot(ev) {
    if (!ev?.slot) return;
    log.debug('call', ev.active ? 'playback slot taken' : 'playback slot freed', { slot: ev.slot, kind: ev.kind, peer: short(ev.peer), streamId: ev.streamId });
    callState.update((s) => {
      const slots = { ...s.slots };
      if (ev.active) slots[ev.slot] = { kind: ev.kind, peer: ev.peer, streamId: ev.streamId };
      else delete slots[ev.slot];
      return { ...s, slots };
    });
    if (ev.kind === 'audio' || ev.kind === 'streamaudio') this.applyVolume(ev.slot);
  }

  onStreamAnnounced(st) {
    if (!st?.streamId) return;
    const s = get(callState);
    const known = s.activeStreams.some((x) => x.streamId === st.streamId);
    callState.update((c) => ({
      ...c,
      activeStreams: [...c.activeStreams.filter((x) => x.streamId !== st.streamId), st],
    }));
    const mine = st.broadcaster === s.self;
    if (!known) log.info('call', 'stream announced', { streamId: st.streamId, kind: st.mediaType, by: short(st.broadcaster), quality: st.qualityId, mine });
    if (!known && !mine && st.mediaType === 'camera') {
      const cams = s.watching.filter((id) => s.activeStreams.find((x) => x.streamId === id)?.mediaType === 'camera');
      if (cams.length < AUTO_WATCH_CAMERAS) this.watchStream(st.streamId);
    }
  }

  onStreamClosed(streamId) {
    callState.update((s) => ({
      ...s,
      activeStreams: s.activeStreams.filter((x) => x.streamId !== streamId),
      watching: s.watching.filter((id) => id !== streamId),
      focusedStreamId: s.focusedStreamId === streamId ? null : s.focusedStreamId,
    }));
  }
}
