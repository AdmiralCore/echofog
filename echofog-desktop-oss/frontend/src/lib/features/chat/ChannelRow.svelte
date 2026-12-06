<script>
  import { accountOf } from '../../stores/callnodes.js';
  import { peerName, peerAvatar } from '../../stores/peers.store.js';
  import { offers } from '../../platform.js';
  import { createEventDispatcher } from 'svelte';
  import { activeChannel, openChannel, voiceRoster } from '../../stores/chats.js';
  import { me } from '../../stores/session.js';
  import { callState } from '../../services/call.service.js';
  import { isCallActive, peerInfo, stageExpanded } from '../../stores/call.store.js';
  import { t } from '../../i18n/index.js';
  import Avatar from '../../components/ui/Avatar.svelte';
  import Icon from '../../components/ui/Icon.svelte';
  import { useChat } from './context.js';
  import { badgeLabels } from '../../notifychoices.js';

  /** One text channel or voice room of a space's column (ChannelBar), with who is in a room. The
   *  column handles its settings (edit) and the dragging. */
  export let ch;
  export let conv;
  export let manage = false;
  export let inRoom = '';
  export let over = false;

  const dispatch = createEventDispatcher();
  const { nameOf } = useChat();
  // The call layer names people by their device id, the rest of the window by its peer id: in the
  // room I am in, my own row is the call's own self (`$callState.self`), not `$me.id`, or the same
  // person is listed twice — once as "You" and once by the hex of the device.
  $: selfId = (inRoom === ch.id && $callState.self) || $me.id;
  // in the room I am in, the live call is the truth (the channel list is read again only on a core event
  // and lags behind a join); in the others the list's members, as before
  $: members = inRoom === ch.id
    ? [...new Set([selfId, ...($callState.members?.length ? $callState.members : ch.call?.members || [])])]
    : $voiceRoster[ch.id] || ch.call?.members || [];
  $: people = members.length;
  $: lab = badgeLabels(ch.unread, ch.mentions);
  // the last message of a text channel (T11.3e): who wrote it and the start of it, so a column says what is new
  $: lastLine = ch.last && !ch.voice
    ? (ch.last.author && !ch.last.mine ? $nameOf(ch.last.author) + ': ' : '') + (ch.last.deleted ? $t('chats.deletedMsg') : ch.last.text || (ch.last.file ? ch.last.file.name : ''))
    : '';

  // a text channel opens its feed and folds a live call of this space into the small window;
  // the room of that call (its row or its people) brings the stage back
  const callHere = () => $isCallActive && $peerInfo.chatId === conv.id;
  function openText() {
    if (callHere()) stageExpanded.set(false);
    openChannel(ch.id);
  }
  function enterRoom() {
    if (inRoom === ch.id) stageExpanded.set(true);
    else dispatch('room', ch);
  }
</script>

{#if !ch.voice || offers('groupCall')}
<!-- svelte-ignore a11y-no-static-element-interactions -->
<div class="chan-row" class:over draggable={manage} on:dragstart on:dragover on:dragleave on:drop on:contextmenu={(e) => dispatch('edit', e)}>
  {#if ch.voice}
    <button class="chan room" class:here={inRoom === ch.id} disabled={!(ch.canJoin ?? conv.can.call)}
      title={inRoom === ch.id ? $t('chats.inRoom') : $t('chats.joinRoom')} on:click={enterRoom}>
      <span class="ci" class:stream={ch.stream}><Icon name={ch.stream ? 'live' : 'volume'} size={16} /></span>
      <span class="cb"><span class="nm">{ch.name}</span><span class="pv">{ch.stream ? $t('layout.roomStream') : people ? $t('layout.roomPeople', { n: people }) : $t('layout.roomEmpty')}</span></span>
    </button>
  {:else}
    <button class="chan" class:on={$activeChannel === ch.id} class:unread={ch.unread > 0} title={ch.topic || ch.name} on:click={openText}>
      <span class="ci"><Icon name="hash" size={16} /></span>
      <span class="cb"><span class="nm">{ch.name}</span>{#if lastLine}<span class="pv">{lastLine}</span>{:else if ch.topic}<span class="pv">{ch.topic}</span>{/if}</span>
      {#if (ch.unread > 0 || ch.mentions > 0) && $activeChannel !== ch.id}{#if lab.at}<span class="badge mention" title={$t('chats.mentionsTitle', { n: ch.mentions })}>{lab.at}</span>{/if}{#if lab.n}<span class="badge">{lab.n}</span>{/if}
      {:else if ch.readOnly}<span class="ro-ic" title={$t('chats.readOnlyChannel')}><Icon name="lock" size={12} /></span>
      {:else if ch.slowSecs}<span class="ro-ic" title={$t('chats.slowOn', { s: ch.slowSecs })}><Icon name="clock" size={12} /></span>{/if}
    </button>
  {/if}
  {#if offers('notify')}<button class="icon tiny gear" title={$t('chatnotify.title')} aria-label={$t('chatnotify.title')} on:click={(e) => dispatch('notify', e)}><Icon name="bell" size={13} /></button>{/if}
  {#if manage}<button class="icon tiny gear" title={$t('chats.channelSettings')} aria-label={$t('chats.channelSettings')} on:click={(e) => dispatch('edit', e)}><Icon name="settings" size={13} /></button>{/if}
</div>
{#if ch.voice && members.length}
  <!-- svelte-ignore a11y-click-events-have-key-events a11y-no-static-element-interactions -->
  <div class="in-room" class:joinable={inRoom === ch.id || (ch.canJoin ?? conv.can.call)} on:click={() => (inRoom === ch.id || (ch.canJoin ?? conv.can.call)) && enterRoom()}>
    {#each members as id (id)}
      <!-- my own row, and a second device of mine, are "You" -->
      <!-- in the room I am in the people are the call's: named and pictured as its roster does -->
      {@const label = id === selfId ? $t('chats.You') : $accountOf(id) === $me.id ? $t('chats.You') : inRoom === ch.id ? $peerName(id) : $nameOf(id)}
      <div class="who-in"><Avatar id={$accountOf(id)} name={label} src={inRoom === ch.id ? $peerAvatar(id) : ''} size={18} /><span class="nm">{label}</span></div>
    {/each}
  </div>
{/if}
{/if}

