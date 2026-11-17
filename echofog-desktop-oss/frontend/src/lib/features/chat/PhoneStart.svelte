<script>
  import { createEventDispatcher, onMount } from 'svelte';
  import { App } from '../../api.js';
  import { t, tr } from '../../i18n/index.js';
  import { send } from '../../stores/chats.js';
  import { peerName } from '../../stores/peers.store.js';
  import Modal from '../../components/ui/Modal.svelte';
  import { startMetadata, validWord, PHONE_LIMITS } from '../../telephone.js';

  /** Starts a broken telephone game in a group (docs/protocol/v2/telephone.md §2): who plays, in which order, and the first word. */
  export let conv;

  const dispatch = createEventDispatcher();
  let all = []; // the members of the group
  let members = []; // the others of the group
  let picked = []; // in the order they were chosen: the order of play, after the starter
  let word = '';
  let error = '';
  let busy = false;

  onMount(async () => {
    try {
      all = (await App.ListGroupMembers(conv.groupId)) || [];
      members = all.filter((x) => !x.isMe);
    } catch (_) { all = []; members = []; }
  });

  $: ready = picked.length + 1 >= PHONE_LIMITS.minPlayers && picked.length + 1 <= PHONE_LIMITS.maxPlayers && validWord(word.trim());
  const toggle = (id) => (picked = picked.includes(id) ? picked.filter((x) => x !== id) : [...picked, id]);

  async function begin() {
    if (!ready || busy) return;
    busy = true;
    error = '';
    try {
      const me = (all.find((x) => x.isMe) || {}).peerId; // members are known by their node ids
      const meta = startMetadata([me, ...picked], word.trim());
      if (await send(tr('telephone.fallbackStart'), { metadata: meta })) dispatch('close');
      else error = tr('telephone.err');
    } catch (_) {
      error = tr('telephone.err');
    }
    busy = false;
  }
</script>

<Modal width={420} label={$t('telephone.title')} on:close={() => dispatch('close')}>
  <form class="start" on:submit|preventDefault={begin}>
    <h3>{$t('telephone.title')}</h3>
    <p class="small muted">{$t('telephone.pick')}</p>
    <ul>
      {#each members as mb (mb.peerId)}
        <li>
          <label>
            <input type="checkbox" checked={picked.includes(mb.peerId)} on:change={() => toggle(mb.peerId)} />
            <span>{$peerName(mb.peerId)}</span>
            {#if picked.includes(mb.peerId)}<span class="small muted">{picked.indexOf(mb.peerId) + 2}</span>{/if}
          </label>
        </li>
      {/each}
    </ul>
    <input type="text" bind:value={word} maxlength="40" placeholder={$t('telephone.wordHint')} />
    {#if picked.length + 1 < PHONE_LIMITS.minPlayers}<p class="small muted">{$t('telephone.needMore')}</p>{/if}
    {#if error}<p class="small error">{error}</p>{/if}
    <div class="acts">
      <button type="button" class="ghost" on:click={() => dispatch('close')}>{$t('telephone.cancel')}</button>
      <button type="submit" class="primary" disabled={!ready || busy}>{$t('telephone.begin')}</button>
    </div>
  </form>
</Modal>

<style>
  .start { display: flex; flex-direction: column; gap: 8px; }
  ul { list-style: none; margin: 0; padding: 0; max-height: 220px; overflow: auto; }
  label { display: flex; gap: 8px; align-items: center; padding: 3px 0; }
  .acts { display: flex; gap: 8px; justify-content: flex-end; }
</style>
