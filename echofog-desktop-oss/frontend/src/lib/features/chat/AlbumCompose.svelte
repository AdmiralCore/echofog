<script>
  /** Pictures and videos chosen at once wait here for their one caption. */
  import { albumDraft } from '../../stores/album.js';
  import { sendAlbum } from '../../stores/files.js';
  import { bytes } from '../../format.js';
  import { t } from '../../i18n/index.js';
  import Modal from '../../components/ui/Modal.svelte';

  let caption = '';
  $: if (!$albumDraft) caption = '';
  const cancel = () => albumDraft.set(null);
  const send = () => sendAlbum(caption);
  function onKey(e) {
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); send(); }
  }
</script>

{#if $albumDraft}
  <Modal label={$t('chats.album.title', { n: $albumDraft.files.length })} width={420} on:close={cancel}>
    <div class="compose">
      <h3>{$t('chats.album.title', { n: $albumDraft.files.length })}</h3>
      <ul>
        {#each $albumDraft.files as f (f.token)}<li><span>{f.name}</span><span class="faint small">{bytes(f.size)}</span></li>{/each}
      </ul>
      <textarea rows="2" bind:value={caption} placeholder={$t('chats.album.caption')} aria-label={$t('chats.album.caption')} on:keydown={onKey}></textarea>
      <div class="acts">
        <button type="button" class="ghost" on:click={cancel}>{$t('common.cancel')}</button>
        <button type="button" class="primary" on:click={send}>{$t('chats.album.send')}</button>
      </div>
    </div>
  </Modal>
{/if}

<style>
  .compose { display: flex; flex-direction: column; gap: 12px; padding: 16px; }
  h3 { margin: 0; }
  ul { margin: 0; padding: 0; list-style: none; max-height: 200px; overflow: auto; }
  li { display: flex; justify-content: space-between; gap: 12px; padding: 2px 0; }
  li span:first-child { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
  textarea { width: 100%; resize: vertical; }
  .acts { display: flex; justify-content: flex-end; gap: 8px; }
</style>
