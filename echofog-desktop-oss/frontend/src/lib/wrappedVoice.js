// Records how long this device spends in the calls of a group, for the recap (docs/protocol/v2/wrapped.md §1).
// The record is the device's own and unsigned: it is kept in this window's storage, shown only to its owner and
// never sent anywhere. It watches the call state; it changes nothing in the call.

import { get } from 'svelte/store';
import { callState } from './services/call.service.js';
import { peerInfo } from './stores/call.store.js';
import { addVoice, loadVoice, saveVoice } from './wrapped.js';

let since = 0;
let group = '';

callState.subscribe((s) => {
  if (s && s.inCall && !since) {
    since = Date.now();
    const chat = (get(peerInfo) && get(peerInfo).chatId) || '';
    group = chat.startsWith('g:') ? chat.slice(2) : '';
  } else if (s && !s.inCall && since) {
    if (group) saveVoice(addVoice(loadVoice(), group, since, Date.now()));
    since = 0;
    group = '';
  }
});
