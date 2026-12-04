<script>
  /** An album over the whole window, one file at a time. Opening a file that is not here yet fetches it. */
  import { transfers, accept, openFile, progress } from '../../stores/files.js';
  import { viewer, closeViewer, pictureOf } from '../../stores/album.js';
  import { isDrawn, onDevice, step, tileTransfer } from '../../album.js';
  import { bytes } from '../../format.js';
  import { t } from '../../i18n/index.js';
  import Icon from '../../components/ui/Icon.svelte';

  $: items = $viewer ? $viewer.m.album.items : [];
  $: index = $viewer ? $viewer.index : 0;
  $: item = items[index] || null;
  $: x = item ? tileTransfer($transfers, item, $viewer.m, $viewer.conv) : null;
  $: name = item?.name || x?.name || '';
  $: here = onDevice(x);

  // asked once per opening: a refusal or a failure is then the person's to retry
  let asked = '';
  $: if (!$viewer) asked = '';
  $: if (x && x.dir === 'in' && x.state === 'offered' && asked !== x.id) { asked = x.id; accept(x.id); }

  const go = (delta) => viewer.update((v) => (v ? { ...v, index: step(v.index, delta, v.m.album.items.length) } : v));
  function onKey(e) {
    if (!$viewer) return;
    if (e.key === 'Escape') closeViewer();
    else if (e.key === 'ArrowLeft') go(-1);
    else if (e.key === 'ArrowRight') go(1);
    else return;
    e.preventDefault();
    e.stopPropagation();
  }
</script>

<svelte:window on:keydown|capture={onKey} />

{#if $viewer && item}
  <!-- svelte-ignore a11y-click-events-have-key-events a11y-no-static-element-interactions -->
  <div class="viewer" role="dialog" aria-modal="true" aria-label={$t('chats.album.title', { n: items.length })} on:click|self={closeViewer}>
    <div class="top">
      <span class="count">{$t('chats.album.photo', { i: index + 1, n: items.length })}</span>
      <span class="name">{name}</span>
      <button type="button" class="nav" aria-label={$t('chats.album.close')} title={$t('chats.album.close')} on:click={closeViewer}><Icon name="close" size={20} /></button>
    </div>
    <button type="button" class="nav side" disabled={index === 0} aria-label={$t('chats.album.prev')} on:click={() => go(-1)}><Icon name="chevronLeft" size={24} /></button>
    <div class="stage">
      {#if here && isDrawn(name)}
        {#await pictureOf(item.fid)}
          <p>{$t('chats.album.loading')}</p>
        {:then url}
          {#if url}<img src={url} alt={name} />{:else}<button type="button" class="act" on:click={() => openFile(x)}>{$t('chats.album.open')}</button>{/if}
        {/await}
      {:else if here}
        <p>{name} · {bytes(x.size)}</p>
        <button type="button" class="act" on:click={() => openFile(x)}>{$t('chats.album.open')}</button>
      {:else if x && x.state === 'active'}
        <p>{$t('chats.album.loading')} {Math.round(progress(x) * 100)}%</p>
      {:else if x && x.dir === 'in' && (x.state === 'failed' || x.state === 'offered' || x.cleared)}
        <p>{$t('chats.album.failed')}</p>
        <button type="button" class="act" on:click={() => accept(x.id)}>{$t('chats.album.retry')}</button>
      {:else}
        <p>{$t('chats.album.unavailable')}</p>
      {/if}
    </div>
    <button type="button" class="nav side" disabled={index === items.length - 1} aria-label={$t('chats.album.next')} on:click={() => go(1)}><Icon name="chevronRight" size={24} /></button>
  </div>
{/if}

<style>
  .viewer { position: fixed; inset: 0; z-index: var(--z-modal); display: grid; grid-template: auto 1fr / auto 1fr auto; align-items: center; gap: 8px; padding: 12px; background: rgba(0, 0, 0, 0.92); color: #fff; }
  .top { grid-column: 1 / -1; display: flex; align-items: center; gap: 12px; min-width: 0; }
  .name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; opacity: 0.7; }
  .stage { display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 12px; min-width: 0; min-height: 0; height: 100%; pointer-events: none; }
  .stage > * { pointer-events: auto; }
  img { max-width: 100%; max-height: calc(100vh - 80px); object-fit: contain; }
  .nav { background: transparent; border: 0; color: #fff; padding: 8px; cursor: pointer; }
  .nav:disabled { opacity: 0.25; cursor: default; }
  .act { padding: 8px 16px; }
</style>
