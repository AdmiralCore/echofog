<script>
  import { profile } from '../../stores/session.js';
  import { displayName } from '../../contact.js';
  import { view, focus } from '../../stores/nav.js';
  import { netStatus, netState, netText } from '../../stores/net.js';
  import { anon } from '../../stores/anon.js';
  import { callState } from '../../services/call.service.js';
  import { isCallActive, toggleMute, toggleDeafen } from '../../stores/call.store.js';
  import { t } from '../../i18n/index.js';
  import Avatar from '../../components/ui/Avatar.svelte';
  import Icon from '../../components/ui/Icon.svelte';

  /** The "you" card at the foot of a column: who I am, whether the network is up, the microphone and
   *  the headphones (while there is a call) and the way to settings. */
  $: myName = ($displayName || '').trim() || $profile || $t('layout.you');
  $: online = netState($netStatus) === 'connected' && $netStatus.peerCount > 0;
  $: s = $callState;
  // no entry node yet: the way to add one is the Settings part where the entry nodes are kept
  function openEntryNodes() { focus.set('bootstrap'); view.set('settings'); }
</script>

<div class="selfbar">
  <span class="sc-av">
    <Avatar id={$profile} name={myName} size={36} />
    <span class="sc-dot" class:on={online} class:busy={netState($netStatus) === 'connecting'}></span>
  </span>
  <div class="sc-who">
    {#if $anon && $anon.running && !$anon.broken && $isCallActive}
      <!-- in a call there is no room for the line: the icon keeps it, the tooltip says it -->
      <span class="sc-name"><b>{myName}</b><span class="sc-anon ic" title={$t('anon.now.' + $anon.seenBy)} aria-label={$t('anon.now.' + $anon.seenBy)} role="img"><Icon name="eyeOff" size={13} /></span></span>
    {:else}
      <b>{myName}</b>
      {#if $anon && $anon.running && !$anon.broken}<span class="sc-anon" title={$t('anon.now.' + $anon.seenBy)}><Icon name="eyeOff" size={12} /> {$t('anon.badge.' + $anon.seenBy)}</span>{/if}
    {/if}
    <span class="sc-net" title={netText($netStatus, $t)}>{netText($netStatus, $t)}</span>
    {#if netState($netStatus) === 'no-entry'}<button class="sc-link" on:click={openEntryNodes}>{$t('shell.noEntryOpen')}</button>{/if}
  </div>
  {#if $isCallActive}
    <button class="ib" class:off={s.isMicMuted} title={s.isMicMuted ? $t('call.unmute') : $t('call.mute')} aria-label={s.isMicMuted ? $t('call.unmute') : $t('call.mute')} aria-pressed={s.isMicMuted} on:click={toggleMute}><Icon name={s.isMicMuted ? 'micOff' : 'mic'} size={17} /></button>
    <button class="ib" class:off={s.isDeafened} title={s.isDeafened ? $t('call.undeafen') : $t('call.deafen')} aria-label={s.isDeafened ? $t('call.undeafen') : $t('call.deafen')} aria-pressed={s.isDeafened} on:click={toggleDeafen}><Icon name={s.isDeafened ? 'headphonesOff' : 'headphones'} size={17} /></button>
  {/if}
  <button class="ib" title={$t('layout.settings')} aria-label={$t('layout.settings')} on:click={() => view.set('settings')}><Icon name="settings" size={17} /></button>
</div>

<style>
  .selfbar { display: flex; align-items: center; gap: 4px; margin: 6px 10px 10px; padding: 8px 8px 8px 10px; border-radius: var(--r-xl); background: var(--surface-2); flex: none; }
  .sc-av { position: relative; flex: none; margin-right: 6px; }
  .sc-dot { position: absolute; right: -1px; bottom: -1px; width: 11px; height: 11px; border-radius: 50%; background: var(--faint); border: 2px solid var(--surface-2); }
  .sc-dot.on { background: var(--ok); }
  .sc-dot.busy { background: var(--warn); }
  .sc-who { text-align: left; flex: 1; min-width: 0; display: flex; flex-direction: column; line-height: 1.25; }
  .sc-who b { font-size: var(--fs-sm); font-weight: var(--fw-semibold); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .sc-who span { font-size: var(--fs-xs); color: var(--faint); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .sc-link { padding: 0; margin: 0; border: none; background: none; color: var(--accent-fg); font-size: var(--fs-xs); text-align: left; cursor: pointer; }
  .sc-link:hover { text-decoration: underline; }
  .ib { width: 30px; height: 30px; padding: 0; border: none; border-radius: var(--r-md); display: grid; place-items: center; flex: none; background: transparent; color: var(--muted); }
  .ib:hover:not(:disabled) { background: var(--hover); color: var(--text); border: none; }
  .ib.off { color: var(--danger-fg); }
  .sc-who span.sc-net { white-space: normal; overflow-wrap: anywhere; }
  .sc-who span.sc-name { color: var(--text); display: flex; align-items: center; gap: 5px; min-width: 0; }
  .sc-name b { min-width: 0; }
  .sc-who span.sc-anon.ic { flex: none; }
  .sc-who span.sc-anon { display: inline-flex; align-items: center; gap: 4px; color: var(--ok-fg); }
</style>
