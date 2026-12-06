<script>
  // "This account is already open on another device: here it is read-only." Shows only on a device that the core
  // refuses to write from (MULTIDEVICE-1); the button signs the list where this device is the main one.
  import { onMount } from 'svelte';
  import { t } from '../i18n/index.js';
  import { App, errText } from '../api.js';
  import { showDeviceBanner } from '../devicebanner.js';

  let state = null;
  let busy = false;
  let error = '';

  async function refresh() {
    try {
      state = await App.GetDeviceState();
    } catch {
      state = null;
    }
  }

  async function makePrimary() {
    busy = true;
    error = '';
    try {
      await App.MakeDevicePrimary();
      await refresh();
    } catch (e) {
      error = errText(e);
    } finally {
      busy = false;
    }
  }

  onMount(() => {
    refresh();
    const timer = setInterval(refresh, 15000);
    return () => clearInterval(timer);
  });
</script>

{#if showDeviceBanner(state)}
  <div class="device" role="status">
    <p class="small grow">{$t('devices.readOnly')}</p>
    <button class="primary small" disabled={busy} on:click={makePrimary}>{$t('devices.makePrimary')}</button>
    {#if error}<p class="error small">{error}</p>{/if}
  </div>
{/if}

<style>
  .device { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin: 0 10px 8px; padding: 10px 12px; border-radius: var(--r-xl); background: var(--surface-2); }
</style>
