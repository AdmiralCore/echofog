<script>
  import { chats, dismissAllRequests } from '../../stores/chats.js';
  import { waitingRequests } from '../../requests.js';
  import { isV2 } from '../../stores/protocol.js';
  import { ask } from '../../stores/dialog.js';
  import { errText } from '../../api.js';
  import { t } from '../../i18n/index.js';

  /** Above the chat list while message requests wait: remove them all in one step. */
  let busy = false;
  let error = '';
  $: waiting = waitingRequests($chats, $isV2);

  async function all() {
    if (!(await ask({ message: $t('chats.confirm.dismissAll', { n: waiting.length }), confirm: $t('chats.dismissAll'), danger: true }))) return;
    busy = true;
    error = '';
    try { await dismissAllRequests(); } catch (err) { error = errText(err); } finally { busy = false; }
  }
</script>

{#if waiting.length}
  <div class="bar">
    <span class="grow small muted">{$t('chats.requestsWaiting', { n: waiting.length })}</span>
    <button class="ghost small" on:click={all} disabled={busy}>{$t('chats.dismissAll')}</button>
  </div>
  {#if error}<p class="small error bar">{error}</p>{/if}
{/if}

<style>
  .bar { display: flex; align-items: center; gap: 8px; margin: 0 10px 6px; }
</style>
