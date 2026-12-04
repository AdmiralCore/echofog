<script>
  import { otherRoom, otherRoomView, goToOther } from '../../stores/rooms.js';
  import { callState } from '../../services/call.service.js';
  import { peerInfo } from '../../stores/call.store.js';
  import { t } from '../../i18n/index.js';

  /** Over a voice channel we are talking in: it has one more room, and the way there. */
  export let conv;

  $: view = otherRoomView($otherRoom, $callState, $peerInfo, conv.id);
</script>

{#if view}
  <div class="small other-room" role="status">
    <span>{$t('chats.otherRoom', { n: view.n })}</span>
    <button class="ghost small" on:click={goToOther}>{$t('chats.otherRoomGo')}</button>
  </div>
{/if}
