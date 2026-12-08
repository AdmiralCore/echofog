<script>
  // "Messages do not arrive in the background — turn on", on Android only. It shows what the host
  // says; the button only asks. The question itself is the host's own dialog, so the choice is
  // the user's and there is nothing to remember here.
  import { onMount } from 'svelte';
  import { t } from '../i18n/index.js';
  import { showStayBanner } from '../staybanner.js';

  const host = typeof window !== 'undefined' ? window.__efandroid : undefined;

  let connected = null;
  let busy = false;

  async function refresh() {
    try {
      connected = await host.connection();
    } catch {
      connected = null;
    }
  }

  async function turnOn() {
    busy = true;
    try {
      connected = await host.setConnection(true);
    } catch {
      /* the host said no or failed: the banner stays */
    } finally {
      busy = false;
    }
  }

  onMount(() => {
    if (!host) return;
    refresh();
    const show = () => document.visibilityState === 'visible' && refresh();
    document.addEventListener('visibilitychange', show);
    return () => document.removeEventListener('visibilitychange', show);
  });
</script>

{#if showStayBanner({ phone: !!host, connected })}
  <div class="stay" role="status">
    <p class="small grow">{$t('android.stayBanner')}</p>
    <button class="primary small" disabled={busy} on:click={turnOn}>{$t('android.stayBannerAction')}</button>
  </div>
{/if}

<style>
  .stay { display: flex; align-items: center; gap: 8px; margin: 0 10px 8px; padding: 10px 12px; border-radius: var(--r-xl); background: var(--surface-2); }
</style>
