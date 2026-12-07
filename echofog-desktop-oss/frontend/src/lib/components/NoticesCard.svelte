<script>
  // Notifications of the phone: whether they may name the chat and hold the text (off unless chosen).
  import { onMount } from 'svelte';
  import { App, errText } from '../api.js';
  import Icon from './ui/Icon.svelte';
  import { t } from '../i18n/index.js';

  let show = null; // null: the node has no such setting
  let error = '';
  let busy = false;

  async function load() {
    try {
      show = !!(await App.NoticeShowText());
    } catch (_) {
      show = null;
    }
  }

  async function set(on) {
    busy = true;
    error = '';
    try {
      await App.SetNoticeShowText(on);
    } catch (err) {
      error = errText(err);
    } finally {
      await load();
      busy = false;
    }
  }

  onMount(load);
</script>

{#if show !== null}
  <div class="card stack">
    <div class="card-head">
      <span class="ico"><Icon name="bell" size={19} /></span>
      <div class="grow"><h2>{$t('android.noticesTitle')}</h2></div>
    </div>
    {#if error}<p class="small error">{error}</p>{/if}
    <label class="check">
      <input type="checkbox" role="switch" checked={show} disabled={busy} on:change={(e) => set(e.currentTarget.checked)} />
      <span>{$t('android.noticesText')}</span>
    </label>
    <p class="small faint">{$t('android.noticesTextHint')}</p>
  </div>
{/if}
