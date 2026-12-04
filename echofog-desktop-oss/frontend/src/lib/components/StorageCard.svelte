<script>
  // Settings → Storage: what the app keeps on this computer (history, files, voice messages, database, logs),
  // the ten chats with the most files, the media cache with its limit and a button that clears it, and the size
  // under which pictures and video from contacts download by themselves, with a switch of its own for voice messages.
  import { onMount } from 'svelte';
  import { App, errText } from '../api.js';
  import { chats } from '../stores/chats.js';
  import { bytes } from '../format.js';
  import { t } from '../i18n/index.js';
  import { parts, cacheFill, choicesWith, chatName, LIMIT_CHOICES, AUTO_CHOICES, NO_LIMIT } from '../storage.js';
  import Icon from './ui/Icon.svelte';
  import Button from './ui/Button.svelte';
  import Select from './ui/Select.svelte';
  import Toggle from './ui/Toggle.svelte';

  let u = null; // what the core says (StorageUsageDTO)
  let error = '';
  let busy = false;
  let confirming = false;
  let result = '';

  const limitLabel = (n) => (n >= NO_LIMIT ? $t('storage.noLimit') : bytes(n));
  $: limitOptions = u ? choicesWith(LIMIT_CHOICES, u.mediaLimit).map((n) => ({ value: String(n), label: limitLabel(n) })) : [];
  $: autoOptions = u
    ? choicesWith(AUTO_CHOICES, u.autoDownloadMax).map((n) => ({ value: String(n), label: n === 0 ? $t('storage.autoOff') : $t('storage.autoUpTo', { size: bytes(n) }) }))
    : [];
  $: segs = parts(u);
  $: fill = cacheFill(u);

  async function load() {
    try {
      u = await App.GetStorageUsage();
      error = '';
    } catch (err) {
      error = errText(err, $t('storage.loadFailed'));
    }
  }

  async function run(fn) {
    busy = true;
    error = '';
    try {
      await fn();
    } catch (err) {
      error = errText(err);
    } finally {
      busy = false;
    }
    await load();
  }

  const setLimit = (e) => run(() => App.SetMediaLimit(Number(e.target.value)));
  const setAuto = (e) => run(() => App.SetAutoDownload(Number(e.target.value)));
  const setVoiceAuto = (e) => run(() => App.SetVoiceAutoDownload(e.detail));

  async function clear() {
    confirming = false;
    result = '';
    await run(async () => {
      const r = await App.ClearMediaCache();
      result = r && r.files > 0 ? $t('storage.cleared', { n: r.files, size: bytes(r.bytes) }) : $t('storage.clearedNone');
    });
  }

  onMount(load);
</script>

<section class="card stack" id="s-storage">
  <div class="card-head">
    <span class="ico"><Icon name="folder" size={16} /></span>
    <div class="grow">
      <h2>{$t('storage.title')}</h2>
      <p class="small muted">{$t('storage.hint')}</p>
    </div>
    <Button variant="ghost" size="sm" disabled={busy} on:click={load}>{$t('storage.refresh')}</Button>
  </div>
  {#if error}<p class="small error" role="alert">{error}</p>{/if}

  {#if u}
    <div class="total"><span class="muted small">{$t('storage.total')}</span> <strong>{bytes(u.total)}</strong></div>
    <div class="bar" role="img" aria-label={$t('storage.total') + ': ' + bytes(u.total)}>
      {#each segs as s (s.key)}<span style="width:{s.pct}%;background:{s.color}"></span>{/each}
    </div>
    <ul class="parts">
      {#each segs as s (s.key)}
        <li><span class="dot" style="background:{s.color}"></span><span class="grow">{$t('storage.part.' + s.key)}</span><span class="num">{bytes(s.bytes)}</span></li>
      {/each}
    </ul>

    <div class="sub">
      <h3>{$t('storage.chats')}</h3>
      {#if u.chats.length}
        <ul class="parts">
          {#each u.chats as c (c.chatId)}
            <li><span class="grow name">{chatName(c.chatId, $chats)}</span><span class="small muted">{$t('storage.chatFiles', { n: c.files })}</span><span class="num">{bytes(c.bytes)}</span></li>
          {/each}
        </ul>
      {:else}
        <p class="small muted">{$t('storage.chatsNone')}</p>
      {/if}
    </div>

    <div class="sub">
      <h3>{$t('storage.cache')}</h3>
      <p class="small muted">{$t('storage.cacheHint')}</p>
      <div class="meter" role="img" aria-label={$t('storage.used', { used: bytes(u.media), limit: limitLabel(u.mediaLimit) })}><span style="width:{Math.round(fill * 100)}%" class:full={fill >= 1}></span></div>
      <p class="small muted">{$t('storage.used', { used: bytes(u.media), limit: limitLabel(u.mediaLimit) })}</p>
      <div class="row wrap">
        <div class="pick"><Select label={$t('storage.limit')} value={String(u.mediaLimit)} options={limitOptions} disabled={busy} on:change={setLimit} /></div>
        <div class="pick"><Select label={$t('storage.auto')} hint={$t('storage.autoHint')} value={String(u.autoDownloadMax)} options={autoOptions} disabled={busy} on:change={setAuto} /></div>
      </div>
      <Toggle checked={u.voiceAutoDownload} label={$t('storage.voiceAuto')} hint={$t('storage.voiceAutoHint')} disabled={busy} on:change={setVoiceAuto} />
      <div class="row wrap">
        {#if confirming}
          <span class="small">{$t('storage.clearConfirm')}</span>
          <Button variant="danger-solid" size="sm" disabled={busy} on:click={clear}>{$t('storage.clearYes')}</Button>
          <Button variant="ghost" size="sm" on:click={() => (confirming = false)}>{$t('common.cancel')}</Button>
        {:else}
          <Button disabled={busy || u.media === 0} on:click={() => { confirming = true; result = ''; }}>{$t('storage.clear')}</Button>
          <span class="small muted grow">{$t('storage.clearHint')}</span>
        {/if}
      </div>
      {#if result}<p class="small ok" role="status">{result}</p>{/if}
    </div>

    {#if u.downloadDir}
      <div class="row wrap folder">
        <span class="small muted">{$t('storage.folder')}</span>
        <span class="small grow path">{u.downloadDir}</span>
        <Button variant="ghost" size="sm" on:click={() => App.OpenDownloadDir().catch((err) => (error = errText(err)))}>{$t('storage.openFolder')}</Button>
      </div>
    {/if}
  {/if}
</section>

<style>
  .total { display: flex; align-items: baseline; gap: var(--sp-2); }
  .total strong { font-size: var(--fs-lg, 1.1rem); font-variant-numeric: tabular-nums; }
  .bar { display: flex; height: 10px; border-radius: 5px; overflow: hidden; background: var(--surface-2); border: 1px solid var(--border); }
  .bar span { display: block; height: 100%; }
  .parts { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 6px; }
  .parts li { display: flex; align-items: center; gap: var(--sp-2); font-size: var(--fs-md); min-width: 0; }
  .dot { width: 10px; height: 10px; border-radius: 50%; flex: none; }
  .num { font-variant-numeric: tabular-nums; color: var(--muted); white-space: nowrap; }
  .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .sub { display: flex; flex-direction: column; gap: var(--sp-2); padding-top: var(--sp-3); border-top: 1px solid var(--border); }
  .sub h3 { margin: 0; }
  .meter { height: 6px; border-radius: 3px; background: var(--surface-2); overflow: hidden; }
  .meter span { display: block; height: 100%; background: var(--accent); }
  .meter span.full { background: var(--warn, #d9a441); }
  .pick { min-width: 200px; flex: 1 1 200px; max-width: 320px; }
  .folder { padding-top: var(--sp-3); border-top: 1px solid var(--border); }
  .path { overflow-wrap: anywhere; }
</style>
