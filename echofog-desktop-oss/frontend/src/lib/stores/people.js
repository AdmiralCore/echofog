import { derived } from 'svelte/store';
import { chats } from './chats.js';
import { short } from '../format.js';
import { accountOf } from './callnodes.js';

/** My own alias of a contact; '' for somebody who is not one. */
export const aliasOf = derived(chats, ($chats) => {
  const names = new Map($chats.filter((c) => c.kind === 'direct' && !c.request).map((c) => [c.peerId, c.name]));
  return (id) => names.get(id) || '';
});

/** Names people: a contact's alias, else the start of the peer id. The one place that does it. */
export const nameOf = derived([chats, accountOf], ([$chats, $account]) => {
  const names = new Map($chats.filter((c) => c.kind === 'direct').map((c) => [c.peerId, c.name]));
  return (member) => {
    const id = member && $account(member);
    return names.get(id) || (id ? short(id, 4) : '');
  };
});
