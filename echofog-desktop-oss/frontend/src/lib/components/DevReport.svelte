<script>
  /** The log folder and the report for the developer: a zip on the desktop, scrubbed; nothing is sent. */
  import { App, errText } from '../api.js';
  import Button from './ui/Button.svelte';
  import { t } from '../i18n/index.js';

  const onAndroid = typeof window !== 'undefined' && !!window.__efandroid;
  let busy = false;
  let path = '';
  let error = '';

  async function run(fn) {
    error = '';
    busy = true;
    try { await fn(); } catch (err) { error = errText(err); } finally { busy = false; }
  }
  const openFolder = () => run(() => App.OpenLogFolder());
  const build = () => run(async () => { path = await App.BuildDevReport(); });
  const show = () => run(() => App.ShowDevReport());
</script>

{#if !onAndroid}
  <div class="devreport">
    <div class="row">
      <Button size="sm" icon="folder" disabled={busy} on:click={openFolder}>{$t('logs.openFolder')}</Button>
      <Button size="sm" icon="file" disabled={busy} on:click={build}>{$t('logs.devReport')}</Button>
    </div>
    <p class="small muted">{$t('logs.devNote')}</p>
    {#if path}
      <div class="row small ok" role="status">
        <span class="where">{$t('logs.devSaved', { path })}</span>
        <Button size="sm" variant="ghost" icon="folder" on:click={show}>{$t('logs.devShow')}</Button>
      </div>
    {/if}
    {#if error}<div class="small error" role="alert">{error}</div>{/if}
  </div>
{/if}

<style>
  .devreport { display: flex; flex-direction: column; gap: var(--sp-2); }
  .row { display: flex; flex-wrap: wrap; gap: var(--sp-2); align-items: center; }
  p { margin: 0; }
  .where { min-width: 0; word-break: break-all; }
</style>
