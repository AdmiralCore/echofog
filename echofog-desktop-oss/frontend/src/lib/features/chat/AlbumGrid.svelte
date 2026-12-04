<script>
  /** The pictures of an album as a grid. Drawing it downloads nothing: a file that is not on this computer is drawn
   *  by the thumbnail in the metadata, or is a tile with its name and size; the viewer, opened by a press, fetches it. */
  import { transfers, progress } from '../../stores/files.js';
  import { openViewer, pictureOf } from '../../stores/album.js';
  import { groupTag, isDrawn, isVideo, layout, onDevice, tileTransfer } from '../../album.js';
  import { dmThumbs, fileThumb } from '../../thumb.js';
  import { bytes } from '../../format.js';
  import { t } from '../../i18n/index.js';
  import Icon from '../../components/ui/Icon.svelte';
  import { useChat } from './context.js';

  export let m;
  export let conv;

  const chat = useChat();
  $: spans = layout(m.album.items.length);
  // read from the metadata once a message changes, not at every step of a transfer
  $: thumbs = m.album.direct ? dmThumbs(m.meta, m.album.items.length) : m.album.items.map((item) => (item.msg ? fileThumb(item.msg.meta) : null));
  $: tiles = m.album.items.map((item, i) => {
    const x = tileTransfer($transfers, item, m, conv);
    const name = item.name || x?.name || '';
    return { item, x, name, span: spans[i], thumb: thumbs[i]?.url || '', size: item.size || x?.size || 0, picture: onDevice(x) && isDrawn(name) };
  });

  // a tile's own message (a group): its menu acts on that picture; otherwise on the album. Only the first picture
  // carries a caption, so the others offer no edit
  function menu(e, item) {
    e.stopPropagation();
    const own = item.msg;
    if (!own) chat.openMenu(e, m);
    else chat.openMenu(e, groupTag(own.meta)?.i === 0 ? own : { ...own, can: { ...own.can, edit: false } });
  }
</script>

<div class="album" class:solo={tiles.length === 1}>
  {#each tiles as tile, i (tile.item.fid)}
    <button type="button" class="tile span{tile.span}" title={tile.name} aria-label={$t('chats.album.photo', { i: i + 1, n: tiles.length })}
      on:click|stopPropagation={() => openViewer(conv, m, i)} on:contextmenu={(e) => menu(e, tile.item)}>
      {#if tile.picture}
        {#await pictureOf(tile.item.fid)}
          {#if tile.thumb}<img src={tile.thumb} alt={tile.name} />{/if}
        {:then url}
          {#if url || tile.thumb}<img src={url || tile.thumb} alt={tile.name} />{:else}<Icon name="image" size={22} />{/if}
        {/await}
      {:else if tile.thumb}
        <img src={tile.thumb} alt={tile.name} />
        {#if tile.x?.state === 'active'}<span class="over">{Math.round(progress(tile.x) * 100)}%</span>
        {:else if isVideo(tile.name)}<span class="over"><Icon name="play" size={22} /></span>{/if}
      {:else}
        <span class="stub">
          <Icon name={isVideo(tile.name) ? 'play' : 'image'} size={22} />
          <span class="name">{tile.name || $t('chats.album.unavailable')}</span>
          {#if tile.size}<span class="size">{bytes(tile.size)}</span>{/if}
          {#if tile.x?.state === 'active'}<span class="size">{Math.round(progress(tile.x) * 100)}%</span>{/if}
        </span>
      {/if}
    </button>
  {/each}
</div>

<style>
  .album { display: grid; grid-template-columns: repeat(6, 1fr); gap: 3px; width: 320px; max-width: 100%; border-radius: var(--r-lg); overflow: hidden; margin-bottom: 4px; }
  .tile { position: relative; display: grid; place-items: center; aspect-ratio: 1; min-width: 0; padding: 0; border: 0; border-radius: 0; background: var(--surface-2); color: var(--muted); overflow: hidden; cursor: pointer; }
  .tile.span2 { grid-column: span 2; }
  .tile.span3 { grid-column: span 3; }
  .tile.span6 { grid-column: span 6; aspect-ratio: 2 / 1; }
  .album.solo .tile { aspect-ratio: 4 / 3; }
  img { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; }
  .over { position: relative; display: grid; place-items: center; min-width: 36px; height: 36px; padding: 0 8px; border-radius: 18px; background: var(--scrim); color: #fff; font-size: 12px; }
  .stub { display: flex; flex-direction: column; align-items: center; gap: 4px; padding: 8px; min-width: 0; max-width: 100%; }
  .name { max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 12px; }
  .size { font-size: 11px; }
</style>
