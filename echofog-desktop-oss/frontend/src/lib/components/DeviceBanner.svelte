<script>
  // "This account is already open on another device: here it is read-only." Shows only on a device that the core
  // refuses to write from (MULTIDEVICE-1). A profile restored from the phrase is also led to the devices card, where
  // it can become the main one after a warning; the banner itself switches nothing.
  import { onMount } from 'svelte';
  import { t } from '../i18n/index.js';
  import { App } from '../api.js';
  import { showDeviceBanner, offersTakeOver } from '../devicebanner.js';
  import { view, focus } from '../stores/nav.js';

  let state = null;

  async function refresh() {
    try {
      state = await App.GetDeviceState();
    } catch {
      state = null;
    }
  }

  function openDevices() {
    focus.set('devices');
    view.set('settings');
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
    {#if offersTakeOver(state)}
      <p class="small grow">{$t('devices.restored')}</p>
      <button class="small" on:click={openDevices}>{$t('devices.restoredGo')}</button>
    {/if}
  </div>
{/if}

<style>
  .device { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin: 0 10px 8px; padding: 10px 12px; border-radius: var(--r-xl); background: var(--surface-2); }
</style>
