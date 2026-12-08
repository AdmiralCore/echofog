<script>
  // A device removed from the account (DEVICE-REVOKE-1): it says so, and a linked copy erases itself. Once known the screen
  // stays, also when the node is gone after the erasing.
  import { onMount } from 'svelte';
  import { t } from '../i18n/index.js';
  import { App, errText } from '../api.js';

  let gone = ''; // 'erasing' | 'erased' | 'kept' | 'seen'
  let error = '';

  async function check() {
    if (gone) return;
    let state;
    try {
      state = await App.GetDeviceState();
    } catch {
      return;
    }
    if (!state?.revoked || gone) return;
    gone = state.erase ? 'erasing' : 'kept';
    if (!state.erase) return;
    try {
      await App.WipeRevokedDevice();
      gone = 'erased';
    } catch (e) {
      error = errText(e);
    }
  }

  onMount(() => {
    check();
    const timer = setInterval(check, 15000);
    return () => clearInterval(timer);
  });
</script>

{#if gone && gone !== 'seen'}
  <div class="gone" role="alertdialog" aria-modal="true">
    <h2>{$t('devices.gone')}</h2>
    <p>{gone === 'kept' ? $t('devices.goneKept') : gone === 'erased' ? $t('devices.goneErased') : $t('devices.goneErasing')}</p>
    {#if error}<p class="small error">{$t('devices.failed', { text: error })}</p>{/if}
    {#if gone === 'kept'}<button on:click={() => (gone = 'seen')}>OK</button>{/if}
  </div>
{/if}

<style>
  .gone { position: fixed; inset: 0; z-index: 1000; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 12px; padding: 24px; text-align: center; background: var(--surface-1, #111); }
</style>
