import { get } from 'svelte/store';
import { callState } from './services/call.service.js';
import { chatError } from './stores/chats.js';
import { incomingCall } from './stores/call.store.js';
import { playEvent, installClickSounds, preload, startRinging } from './sounds.js';
import { callEvents } from './soundMap.js';

/** Connects sounds to what happens in calls and to errors. Returns a function that undoes it. */
export function bindSounds() {
  preload();
  const offClicks = installClickSounds();

  // the tone of an outgoing call, until it is answered, refused or dropped
  let stopBack = null;
  const endBack = () => { if (stopBack) { stopBack(); stopBack = null; } };

  let prev = get(callState);
  const offCall = callState.subscribe((s) => {
    for (const event of callEvents(prev, s)) {
      if (event === 'call.outgoing') { endBack(); stopBack = startRinging('call.outgoing'); continue; }
      endBack();
      playEvent(event, event.startsWith('call.peer') ? { quiet: true } : undefined);
    }
    if (!s.connecting) endBack();
    prev = s;
  });

  let lastError = '';
  const offErr = chatError.subscribe((e) => {
    if (e && e !== lastError) playEvent('error');
    lastError = e;
  });

  // a soft tune while a call waits for an answer
  let stopRing = null;
  const offRing = incomingCall.subscribe((inc) => {
    if (inc && !stopRing) stopRing = startRinging('call.incoming');
    else if (!inc && stopRing) { stopRing(); stopRing = null; }
  });

  return () => { offClicks(); offCall(); offErr(); offRing(); endBack(); if (stopRing) stopRing(); };
}
