<script>
  import { createEventDispatcher } from 'svelte';
  import { listedChats, forwardMessage } from '../../stores/chats.js';
  import { forwardTargets } from '../../forward.js';
  import { t } from '../../i18n/index.js';
  import Sheet from '../../components/ui/Sheet.svelte';
  import Avatar from '../../components/ui/Avatar.svelte';

  /** Where to forward the message m of the open chat. */
  export let m;

  const dispatch = createEventDispatcher();
  const close = () => dispatch('close');

  let query = '';
  let error = '';
  let busy = false;
  $: targets = forwardTargets($listedChats, !!m.file, query);

  async function pick(conv) {
    if (busy) return;
    busy = true;
    error = await forwardMessage(m.id, conv);
    busy = false;
    if (!error) close();
  }
</script>

<Sheet title={$t('chats.forwardTo')} width={420} on:close={close}>
  <input type="search" bind:value={query} placeholder={$t('chats.forwardFind')} aria-label={$t('chats.forwardFind')} />
  {#if error}<p class="small err" role="alert">{error}</p>{/if}
  <div class="targets">
    {#each targets as c (c.id)}
      <button type="button" class="target" disabled={busy} on:click={() => pick(c)}>
        <Avatar id={c.peerId || c.groupId} name={c.name} src={c.avatar} size={32} />
        <span class="name">{c.name}</span>
      </button>
    {:else}
      <p class="small muted">{$t('chats.forwardNone')}</p>
    {/each}
  </div>
</Sheet>

<style>
  .targets { display: flex; flex-direction: column; gap: 2px; max-height: 50vh; overflow: auto; }
  .target { display: flex; align-items: center; gap: 10px; width: 100%; padding: 8px 10px; border: none; border-radius: 10px; background: transparent; text-align: left; }
  .target:hover:not(:disabled) { background: var(--hover); border: none; }
  .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .err { color: var(--danger); }
</style>
