<script>
  import { onMount } from 'svelte';
  import { screen, boot, lockedByApp } from './lib/stores/session.js';
  import { on } from './lib/api.js';
  import { closeChats } from './lib/stores/chats.js';
  import { panicClear } from './lib/stores/call.store.js';
  import Auth from './lib/views/Auth.svelte';
  import PhoneHome from './lib/views/PhoneHome.svelte';
  import Shell from './lib/views/Shell.svelte';
  import Dialog from './lib/components/ui/Dialog.svelte';
  import Toast from './lib/components/ui/Toast.svelte';
  import StreamLogDialog from './lib/components/call/StreamLogDialog.svelte';
  import PaymentPassword from './lib/components/PaymentPassword.svelte';
  import { finishedLog } from './lib/services/streamlog.js';
  import ScreenPicker from './lib/components/call/ScreenPicker.svelte';
  import { callState } from './lib/services/call.service.js';
  import { t } from './lib/i18n/index.js';

  // The Android app (lib/android/bridge.js sets this over its own bridge): the account is made on
  // the host's screens, and until the desktop's screens work there it has a screen of its own.
  const phone = typeof window !== 'undefined' && !!window.__efandroid;

  onMount(() => {
    // the Go side locked by itself (SEC-REST-1): what the window holds of the session goes, the password comes back
    const off = on('autolock', async () => {
      try { await panicClear(); } catch (_) { /* the node is already stopped */ }
      closeChats();
      lockedByApp();
    });
    if (!phone) boot();
    return off;
  });
</script>

{#if phone}
  <PhoneHome />
{:else if $screen === 'app'}
  <Shell />
  {#if $finishedLog}<StreamLogDialog log={$finishedLog} on:close={() => finishedLog.set(null)} />{/if}
  {#if $callState.sourcePicker}<ScreenPicker sources={$callState.sourcePicker.sources} />{/if}
{:else if $screen === 'loading'}
  <div class="loading">
    <span class="ring" aria-hidden="true"></span>
    <span class="muted small">{$t('shell.starting')}</span>
  </div>
{:else}
  <Auth />
{/if}
<Dialog />
<Toast />
<PaymentPassword />

<style>
  .loading { height: 100%; display: flex; flex-direction: column; gap: 16px; align-items: center; justify-content: center; animation: fade 0.4s ease-out; }
  .ring {
    width: 38px; height: 38px; border-radius: 50%;
    border: 3px solid var(--accent-soft); border-top-color: var(--accent);
    animation: spin 0.9s linear infinite;
  }
</style>
