<script>
  import { onMount } from 'svelte';
  import { screen, boot, lockedByApp } from './lib/stores/session.js';
  import { on } from './lib/api.js';
  import { closeChats } from './lib/stores/chats.js';
  import { panicClear } from './lib/stores/call.store.js';
  import Auth from './lib/views/Auth.svelte';
  import Shell from './lib/views/Shell.svelte';
  import Dialog from './lib/components/ui/Dialog.svelte';
  import Toast from './lib/components/ui/Toast.svelte';
  import StreamLogDialog from './lib/components/call/StreamLogDialog.svelte';
  import PaymentPassword from './lib/components/PaymentPassword.svelte';
  import { finishedLog } from './lib/services/streamlog.js';
  import ScreenPicker from './lib/components/call/ScreenPicker.svelte';
  import { callState } from './lib/services/call.service.js';
  import { t } from './lib/i18n/index.js';

  // a start that waits for the previous run to let the profile go (app_quit.go)
  let closingPrevious = false;

  onMount(() => {
    const offClosing = on('profile_closing', (waiting) => { closingPrevious = waiting; });
    // the Go side locked by itself (SEC-REST-1): what the window holds of the session goes, the password comes back
    const off = on('autolock', async () => {
      try { await panicClear(); } catch (_) { /* the node is already stopped */ }
      closeChats();
      lockedByApp();
    });
    boot();
    return () => { off(); offClosing(); };
  });
</script>

{#if $screen === 'app'}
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
{#if closingPrevious}
  <div class="loading waiting" role="status">
    <span class="ring" aria-hidden="true"></span>
    <span class="muted small">{$t('shell.closingPrevious')}</span>
  </div>
{/if}
<Dialog />
<Toast />
<PaymentPassword />

<style>
  .loading { height: 100%; display: flex; flex-direction: column; gap: 16px; align-items: center; justify-content: center; animation: fade 0.4s ease-out; }
  .waiting { position: fixed; inset: 0; z-index: 1000; background: var(--bg); }
  .ring {
    width: 38px; height: 38px; border-radius: 50%;
    border: 3px solid var(--accent-soft); border-top-color: var(--accent);
    animation: spin 0.9s linear infinite;
  }
</style>
