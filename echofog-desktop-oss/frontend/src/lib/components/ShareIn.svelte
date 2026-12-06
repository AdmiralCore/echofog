<script>
  // "Who to send to": what another app shared (a text, files) goes to a chat the user picks. Files go the way of a
  // chosen file (the host copies each into its own outbox and asks); the text goes into the field of the chat, not out.
  import { onMount } from 'svelte';
  import { backLayer } from '../back.js';
  import { App } from '../api.js';
  import { t } from '../i18n/index.js';
  import { chats, openChat } from '../stores/chats.js';
  import { sendShared } from '../stores/files.js';
  import { draftOf, keepDraft } from '../stores/drafts.js';
  import { view } from '../stores/nav.js';
  import { shareIn } from '../stores/sharein.js';
  import { chatsFor, mergeDraft } from '../sharein.js';
  import Avatar from './ui/Avatar.svelte';

  let query = '';
  let busy = false;
  let input;

  const layer = backLayer(() => close());
  $: share = $shareIn;
  $: list = chatsFor($chats, query);
  $: layer.set(!!share);

  async function close() {
    if (busy) return;
    shareIn.set(null);
    query = '';
    try { await App.DropShare(); } catch (_) { /* the host forgets it when the app is closed */ }
  }

  async function choose(conv) {
    if (busy || !share) return;
    busy = true;
    const { text, files } = share;
    try {
      if (text) keepDraft(conv.id, { ...draftOf(conv.id), text: mergeDraft(draftOf(conv.id).text, text) });
      if (files > 0) await sendShared(conv, files);
    } finally {
      busy = false;
    }
    shareIn.set(null);
    query = '';
    try { await App.DropShare(); } catch (_) { /* as above */ }
    view.set('chats');
    await openChat(conv.id);
  }

  $: if (share) setTimeout(() => input?.focus(), 0);
  onMount(() => layer.destroy);
</script>

{#if share}
  <div class="veil" role="presentation" on:click|self={close}>
    <div class="sheet" role="dialog" aria-modal="true" aria-label={$t('share.title')}>
      <header>
        <h2 class="grow">{$t('share.title')}</h2>
        <button class="ghost small" disabled={busy} on:click={close}>{$t('share.close')}</button>
      </header>
      <p class="small muted">
        {#if share.files > 0}{$t('share.files', { n: share.files })}{/if}
        {#if share.files > 0 && share.text} · {/if}
        {#if share.text}{share.text.length > 80 ? share.text.slice(0, 80) + '…' : share.text}{/if}
      </p>
      <input bind:this={input} type="search" placeholder={$t('share.search')} aria-label={$t('share.search')} bind:value={query} disabled={busy} />
      <div class="list">
        {#each list as c (c.id)}
          <button class="row" disabled={busy} on:click={() => choose(c)}>
            <Avatar id={c.id} name={c.name} size={36} />
            <span class="grow">{c.name}</span>
          </button>
        {:else}
          <p class="small muted">{$t('share.empty')}</p>
        {/each}
      </div>
    </div>
  </div>
{/if}

<style>
  .veil { position: fixed; inset: 0; z-index: 60; display: flex; align-items: flex-end; justify-content: center; background: rgba(0, 0, 0, 0.45); }
  .sheet { width: min(520px, 100%); max-height: 85vh; display: flex; flex-direction: column; gap: 8px; padding: 14px; border-radius: var(--r-xl) var(--r-xl) 0 0; background: var(--surface-1, var(--surface-2)); }
  header { display: flex; align-items: center; gap: 8px; }
  h2 { margin: 0; font-size: 1.1rem; }
  .list { overflow-y: auto; display: flex; flex-direction: column; }
  .row { display: flex; align-items: center; gap: 10px; padding: 8px; border: 0; background: transparent; text-align: left; }
</style>
