<script>
  // The chat's notification choices in the info panel (WIRE-CHAT-NOTIFY-1): what it tells the user about, and
  // silencing it for an hour or eight hours, or turning the sound back on. The settings are this device's.
  import { onMount } from 'svelte';
  import { App, errText } from '../../api.js';
  import { t } from '../../i18n/index.js';
  import { NOTIFY_MODES, MUTE_CHOICES } from '../../notifychoices.js';
  import { setChatNotify, muteChat } from '../../chatnotify.js';

  /** the chat in view (its ref is what the node keys the settings by) */
  export let conv;

  let mode = 'all';
  let mutedUntil = 0;
  let err = '';
  // the silence runs until mutedUntil (unix seconds): shown only while it runs
  $: silenced = mutedUntil > Math.floor(Date.now() / 1000);
  $: untilText = new Date(mutedUntil * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });

  onMount(async () => {
    try {
      mode = (await App.ChatNotify(conv.ref)) || 'all';
      mutedUntil = (await App.ChatMutedUntil(conv.ref)) || 0;
    } catch (e) {
      err = errText(e);
    }
  });

  async function pickMode(m) {
    err = '';
    try {
      await setChatNotify(conv.ref, m);
      mode = m;
    } catch (e) {
      err = errText(e);
    }
  }

  async function mute(choice) {
    err = '';
    try {
      await muteChat(conv.ref, choice);
      mutedUntil = await App.ChatMutedUntil(conv.ref);
    } catch (e) {
      err = errText(e);
    }
  }
</script>

<div class="notify">
  <p class="small faint">{$t('chatnotify.title')}</p>
  <div class="row" role="radiogroup" aria-label={$t('chatnotify.title')}>
    {#each NOTIFY_MODES as m}
      <button type="button" class="ghost small" class:on={mode === m} role="radio" aria-checked={mode === m} on:click={() => pickMode(m)}>{$t('chatnotify.' + m)}</button>
    {/each}
  </div>
  <div class="row">
    {#each MUTE_CHOICES as c}
      <button type="button" class="ghost small" on:click={() => mute(c)}>{$t('chatnotify.' + (c === 'on' ? 'muteOn' : 'mute' + c))}</button>
    {/each}
  </div>
  {#if silenced}<p class="small faint">{$t('chatnotify.mutedUntil', { time: untilText })}</p>{/if}
  {#if err}<p class="small danger-text">{err}</p>{/if}
</div>

<style>
  .notify { display: flex; flex-direction: column; gap: 6px; }
  .row { display: flex; flex-wrap: wrap; gap: 4px; }
  .on { border-color: var(--accent); }
</style>
