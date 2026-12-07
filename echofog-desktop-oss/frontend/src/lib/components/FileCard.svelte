<script>
  /** A file in a chat: what it is, how far it got, and what can be done with it. */
  import { transfers, accept, decline, cancel, openFile, showInFolder, pin, progress, eta } from '../stores/files.js';
  import { bytes, duration } from '../format.js';
  import { t } from '../i18n/index.js';
  import Icon from './ui/Icon.svelte';
  import { failKey, stallKey, withdrawn } from '../filefail.js';
  import { offers, onPhone } from '../platform.js';
  import { openLinkDialog } from '../links.js';

  export let file; // { fid, name, size, thumb, w, h } from the message
  export let mine = false;

  $: xfer = $transfers[file.fid];
  // a file we posted in a group stays offered to the members who have not taken it; it shows
  // progress only while somebody downloads it, and how many have it
  $: shared = mine && !!xfer?.group;
  $: idle = shared && xfer.state === 'active' && !xfer.fetching;
  $: state = xfer ? (idle ? 'offered' : xfer.state) : 'unknown';
  $: size = xfer ? xfer.size : file.size;
  $: pct = Math.round(progress(xfer) * 100);
  $: left = eta(xfer);
  $: ext = (file.name.match(/\.([^.]{1,6})$/) || [])[1] || '';
  // a group's file (.fogzip): opened in the app, with its password, not by the system
  $: groupFile = ext.toLowerCase() === 'fogzip';
  // the file was removed from this computer by the cache limit or by clearing the cache: the message stays
  $: cleared = !!xfer?.cleared && !mine;
  // a phone has no folder to show: its host saves a copy where the user says
  const reveal = onPhone() ? 'files.saveAs' : 'files.showInFolder';
  let busy = false;

  async function run(fn) {
    busy = true;
    try { await fn(); } finally { busy = false; }
  }
</script>

<div class="file" class:mine class:pic={!!file.thumb}>
  {#if file.thumb}
    <!-- svelte-ignore a11y-click-events-have-key-events a11y-no-noninteractive-element-interactions -->
    <img class="thumb" src={file.thumb} alt={file.name} style="aspect-ratio:{file.w} / {file.h}"
      class:open={state === 'done' && !mine} on:click={() => state === 'done' && !mine && openFile(xfer)} />
  {/if}
  <div class="top">
    <span class="ic" class:done={state === 'done'}>
      {#if state === 'active'}<Icon name={mine ? 'upload' : 'download'} size={18} />{:else}<Icon name="file" size={18} />{/if}
      {#if ext && state !== 'active'}<span class="ext">{ext.toUpperCase()}</span>{/if}
    </span>
    <div class="what">
      <span class="name" title={file.name}>{file.name}</span>
      {#if groupFile}<span class="sub">{$t('files.groupFile')}</span>{/if}
      <span class="sub">
        {#if state === 'active'}
          {bytes(xfer.done)} / {bytes(size)}{#if xfer.rate}{' · '}{$t('files.rate', { v: bytes(xfer.rate) })}{/if}{#if left}{' · '}{$t('files.left', { time: duration(left) })}{/if}
        {:else}
          {bytes(size)} · {#if withdrawn(xfer, mine)}{$t('files.st.withdrawn')}{:else if state === 'unknown'}{$t('files.st.unknown')}{:else if shared && state === 'offered'}{$t('files.st.shared')}{:else if state === 'offered'}{mine ? $t('files.st.waitingAccept') : $t('files.st.offered')}{:else}{$t('files.st.' + state)}{/if}
        {/if}
      </span>
      {#if shared && xfer.members}
        <span class="sub delivered">
          <Icon name="check" size={12} /> {$t('files.delivered', { n: xfer.delivered || 0, of: xfer.members })}{#if xfer.fetching}{' · '}{$t('files.fetching', { n: xfer.fetching })}{/if}
        </span>
      {/if}
    </div>
  </div>

  {#if state === 'active'}
    <div class="prog" role="progressbar" aria-valuenow={pct} aria-valuemin="0" aria-valuemax="100" aria-label={$t('files.progress')}>
      <span style="width:{pct}%" class:stalled={xfer.stalled}></span>
    </div>
    {#if xfer.stalled}<span class="note">{$t(stallKey(xfer))}</span>{/if}
  {/if}
  {#if xfer?.error && state === 'failed' && !withdrawn(xfer, mine)}<span class="note err">{$t(failKey(xfer))}</span>{/if}

  <div class="acts">
    {#if state === 'offered' && !mine}
      <button class="primary small with-icon" disabled={busy} on:click={() => run(() => accept(file.fid))}><Icon name="download" size={14} /> {$t('files.accept')}</button>
      <button class="ghost small" disabled={busy} on:click={() => run(() => decline(file.fid))}>{$t('files.decline')}</button>
    {:else if shared && (state === 'active' || state === 'offered')}
      <button class="ghost small" disabled={busy} title={$t('files.stopSharingHint')} on:click={() => run(() => cancel(file.fid))}>{$t('files.stopSharing')}</button>
      {#if xfer.path}<button class="ghost small with-icon" on:click={() => showInFolder(file.fid)}><Icon name="folder" size={14} /> {$t(reveal)}</button>{/if}
    {:else if state === 'active' || (state === 'offered' && mine)}
      <button class="ghost small" disabled={busy} on:click={() => run(() => cancel(file.fid))}>{$t('common.cancel')}</button>
    {:else if state === 'done' && cleared}
      <span class="note">{$t('files.cleared')}</span>
    {:else if state === 'done' && !mine && groupFile && xfer?.path}
      <button class="primary small with-icon" on:click={() => openLinkDialog('', xfer.path)}><Icon name="users" size={14} /> {$t('files.openGroup')}</button>
      <button class="ghost small with-icon" on:click={() => showInFolder(file.fid)}><Icon name="folder" size={14} /> {$t(reveal)}</button>
    {:else if state === 'done' && !mine}
      <button class="small with-icon" on:click={() => openFile(xfer)}><Icon name="external" size={14} /> {$t('files.open')}</button>
      <button class="ghost small with-icon" on:click={() => showInFolder(file.fid)}><Icon name="folder" size={14} /> {$t(reveal)}</button>
      {#if offers('fileStore')}
        <button class="ghost small with-icon" aria-pressed={!!xfer.pinned} disabled={busy} on:click={() => run(() => pin(file.fid, !xfer.pinned))}><Icon name="pin" size={14} /> {xfer.pinned ? $t('files.unpin') : $t('files.pin')}</button>
      {/if}
    {:else if mine && xfer && xfer.path && state !== 'failed'}
      <button class="ghost small with-icon" on:click={() => showInFolder(file.fid)}><Icon name="folder" size={14} /> {$t(reveal)}</button>
    {/if}
  </div>
  {#if !mine && !groupFile && (state === 'offered' || state === 'done')}
    <span class="note">{$t('files.saveHint')}</span>
  {/if}
</div>

<style>
  .thumb { display: block; width: 100%; max-width: 100%; max-height: 260px; object-fit: cover; border-radius: var(--r-lg); margin-bottom: 8px; background: var(--surface-2); }
  .thumb.open { cursor: zoom-in; }
  .file.pic { width: 300px; }
  /* as wide as it likes up to the bubble, which a narrow chat makes small: nothing sticks out */
  .file { display: flex; flex-direction: column; gap: 8px; width: 280px; max-width: 100%; min-width: 0; padding: 2px 0 2px; }
  .top { display: flex; gap: 10px; align-items: center; }
  .ic {
    position: relative; flex: none; width: 40px; height: 40px; border-radius: var(--r-lg); display: grid; place-items: center;
    background: var(--accent-soft); color: var(--accent-fg);
  }
  .ic.done { background: var(--ok-soft); color: var(--ok-fg); }
  .ext { position: absolute; bottom: -4px; right: -6px; padding: 1px 4px; border-radius: var(--r-xs); font-size: 9px; font-weight: var(--fw-bold); letter-spacing: 0.02em; background: var(--surface-1); color: var(--muted); border: 1px solid var(--border); }
  .what { min-width: 0; display: flex; flex-direction: column; gap: 2px; }
  .name { font-weight: var(--fw-semibold); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .sub { font-size: var(--fs-xs); color: var(--muted); font-variant-numeric: tabular-nums; }
  .delivered { display: inline-flex; align-items: center; gap: 4px; }
  .prog { height: 4px; border-radius: var(--r-pill); background: var(--border-strong); overflow: hidden; }
  .prog span { display: block; height: 100%; border-radius: inherit; background: var(--accent); transition: width var(--dur-slow) linear; }
  .prog span.stalled { opacity: 0.5; }
  .note { font-size: var(--fs-xs); color: var(--muted); }
  .note.err { color: var(--danger); }
  .acts { display: flex; gap: 6px; flex-wrap: wrap; min-width: 0; }
  .acts button { max-width: 100%; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .acts:empty { display: none; }
</style>
