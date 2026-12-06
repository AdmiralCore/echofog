<script>
  // "This account is already open on another device: here it is read-only." Shows only on a device that the core
  // refuses to write from (MULTIDEVICE-1). There is no button "make this device the main one" yet: switching before this
  // device holds the history of the main one would fork the log (the core refuses it too, ErrNotCaughtUp); it comes
  // with the sync of the other devices (MULTIDEVICE-SPEC-1, steps 4–5).
  import { onMount } from 'svelte';
  import { t } from '../i18n/index.js';
  import { App } from '../api.js';
  import { showDeviceBanner } from '../devicebanner.js';

  let state = null;

  async function refresh() {
    try {
      state = await App.GetDeviceState();
    } catch {
      state = null;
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
  </div>
{/if}

<style>
  .device { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin: 0 10px 8px; padding: 10px 12px; border-radius: var(--r-xl); background: var(--surface-2); }
</style>
