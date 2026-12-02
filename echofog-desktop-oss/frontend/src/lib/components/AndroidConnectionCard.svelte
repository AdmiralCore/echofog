<script>
  // "Stay connected", on Android only: a foreground service with a permanent notification so that
  // messages arrive at once. Opt-in; without it the app looks for messages from time to time. The
  // switch shows what the host says: switching on opens the host's own question.
  import { onMount } from 'svelte';
  import { errText } from '../api.js';
  import Icon from './ui/Icon.svelte';
  import { t } from '../i18n/index.js';

  const host = typeof window !== 'undefined' ? window.__efandroid : undefined;

  let on = false; // what the host says
  let want = false; // the switch
  let busy = false;
  let error = '';

  async function set() {
    busy = true;
    error = '';
    try {
      on = await host.setConnection(want);
    } catch (err) {
      error = errText(err);
    } finally {
      want = on;
      busy = false;
    }
  }

  onMount(async () => {
    if (!host) return;
    try {
      on = await host.connection();
      want = on;
    } catch (err) {
      error = errText(err);
    }
  });
</script>

{#if host}
  <div class="card stack">
    <div class="card-head">
      <span class="ico"><Icon name="globe" size={19} /></span>
      <div class="grow">
        <h2>{$t('android.connTitle')}</h2>
        <p class="small muted">{$t('android.connHint')}</p>
      </div>
      <input type="checkbox" class="switch" aria-label={$t('android.connTitle')} bind:checked={want} on:change={set} disabled={busy} />
    </div>
    {#if error}<p class="small error">{error}</p>{/if}
  </div>
{/if}
