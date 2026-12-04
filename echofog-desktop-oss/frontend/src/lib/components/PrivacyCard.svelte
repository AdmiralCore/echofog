<script>
  // Privacy: who may write first and who may call, and the people this user blocked.
  import { onMount } from 'svelte';
  import { App, errText } from '../api.js';
  import { short, when } from '../format.js';
  import { loadChats } from '../stores/chats.js';
  import { isV2 } from '../stores/protocol.js';
  import { onPhone } from '../platform.js';
  import Toggle from './ui/Toggle.svelte';
  import Icon from './ui/Icon.svelte';
  import { t, lang } from '../i18n/index.js';

  let privacy = null;
  let fromSpaces = null; // null: the node has no such setting
  let blocked = [];
  let error = '';
  let busy = '';
  let saved = false;
  let receipts = null; // null: the node has no such setting
  let hidden = null; // "do not show my presence"; null: the node has no such setting
  // the phone rings for contacts only and has no choice of it yet: the choice it keeps is sent back as it was
  const takesCalls = !onPhone();

  async function load() {
    try {
      privacy = await App.GetPrivacy();
      blocked = (await App.GetBlockedPeers()) || [];
      try { fromSpaces = !!(await App.AllowContactFromSpaces()); } catch (_) { fromSpaces = null; }
      error = '';
    } catch (err) {
      error = errText(err);
    }
  }

  async function loadReceipts() {
    try {
      receipts = await App.GetReadReceipts();
    } catch (_) {
      receipts = null;
    }
  }

  async function setReceipts(on) {
    busy = 'save';
    error = '';
    try {
      await App.SetReadReceipts(on);
    } catch (err) {
      error = errText(err);
    } finally {
      await loadReceipts();
      busy = '';
    }
  }

  async function loadHidden() {
    try {
      hidden = await App.GetHidePresence();
    } catch (_) {
      hidden = null;
    }
  }

  async function setHidden(on) {
    busy = 'save';
    error = '';
    try {
      await App.SetHidePresence(on);
    } catch (err) {
      error = errText(err);
    } finally {
      await loadHidden();
      busy = '';
    }
  }

  async function set(patch) {
    busy = 'save';
    error = '';
    saved = false;
    try {
      await App.SetPrivacy({ ...privacy, ...patch });
      privacy = { ...privacy, ...patch };
      saved = true;
      setTimeout(() => (saved = false), 1500);
    } catch (err) {
      error = errText(err);
    } finally {
      busy = '';
    }
  }

  async function setFromSpaces(on) {
    busy = 'save';
    error = '';
    fromSpaces = on; // what the switch shows already
    try {
      await App.SetAllowContactFromSpaces(on);
    } catch (err) {
      fromSpaces = !on; // refused, also by the user in the phone's question
      error = errText(err);
    } finally {
      busy = '';
    }
  }

  async function unblock(id) {
    busy = id;
    try {
      await App.UnblockPeer(id);
      await load();
      await loadChats();
    } catch (err) {
      error = errText(err);
    } finally {
      busy = '';
    }
  }

  onMount(() => {
    load();
    loadReceipts();
    loadHidden();
  });
</script>

<div class="card stack">
  <div class="card-head">
    <span class="ico"><Icon name="lock" size={19} /></span>
    <div class="grow">
      <h2>{$t('settings.privacy')}</h2>
      <p class="small muted">{$t(takesCalls ? 'settings.privacyHint' : 'settings.privacyHintMessages')}</p>
    </div>
  </div>
  {#if error}<p class="small error">{error}</p>{/if}

  {#if privacy}
    <label>{$t('settings.whoMessages')}
      <select value={privacy.messages} disabled={!!busy} on:change={(e) => set({ messages: e.currentTarget.value })}>
        <option value="everyone">{$t('settings.who.everyoneRequests')}</option>
        <option value="contacts">{$t('settings.who.contacts')}</option>
      </select>
    </label>
    {#if privacy.messages === 'contacts'}<p class="small faint">{$t('settings.contactsOnlyHint')}</p>{/if}
    {#if takesCalls}
      <label>{$t('settings.whoCalls')}
        <select value={privacy.calls} disabled={!!busy} on:change={(e) => set({ calls: e.currentTarget.value })}>
          <option value="contacts">{$t('settings.who.contacts')}</option>
          <option value="everyone">{$t('settings.who.everyone')}</option>
          <option value="nobody">{$t('settings.who.nobody')}</option>
        </select>
      </label>
      {#if privacy.messages === 'contacts'}<p class="small faint">{$t('settings.callsContactsOnlyHint')}</p>{/if}
      <p class="small faint">{$t('settings.groupCallsNote')}{#if saved} <span class="ok">{$t('settings.savedNow')}</span>{/if}</p>
    {:else if saved}
      <p class="small ok">{$t('settings.savedNow')}</p>
    {/if}
  {/if}

  {#if receipts !== null}
    <label class="check">
      <input type="checkbox" role="switch" checked={receipts} disabled={!!busy} on:change={(e) => setReceipts(e.currentTarget.checked)} />
      <span>{$t('chats.receipts.switch')}</span>
    </label>
    <p class="small faint">{$t('chats.receipts.hint')}</p>
  {/if}

  {#if hidden !== null}
    <label class="check">
      <input type="checkbox" role="switch" checked={hidden} disabled={!!busy} on:change={(e) => setHidden(e.currentTarget.checked)} />
      <span>{$t('chats.hidePresence')}</span>
    </label>
    <p class="small faint">{$t('chats.hidePresenceNote')}</p>
  {/if}

  {#if privacy}
    {#if $isV2 && fromSpaces !== null}
      <div class="card-head">
        <div class="grow">
          <p>{$t('settings.allowFromSpaces')}</p>
          <p class="small faint">{$t('settings.allowFromSpacesHint')}</p>
        </div>
        <Toggle label={$t('settings.allowFromSpaces')} checked={fromSpaces} on:change={(e) => setFromSpaces(e.detail)} />
      </div>
    {/if}

    <div class="sub">
      <div class="eyebrow">{$t('settings.blocked')}</div>
      {#each blocked as b (b.peer_id)}
        <div class="peer-row">
          <span class="grow">{#if b.alias}{b.alias} <span class="faint mono">· {short(b.peer_id)}</span>{:else}<span class="mono">{short(b.peer_id)}</span>{/if}
            {#if b.at}<span class="small faint">· {when(b.at, $lang)}</span>{/if}</span>
          <button class="small" disabled={!!busy} on:click={() => unblock(b.peer_id)}>{$t('chats.unblock')}</button>
        </div>
      {:else}
        <p class="small faint">{$t('settings.blockedEmpty')}</p>
      {/each}
    </div>
  {:else if !error}
    <p class="small faint row"><span class="spinner"></span> {$t('common.loading')}</p>
  {/if}
</div>

<style>
  .sub { display: flex; flex-direction: column; gap: 8px; }
  .peer-row { display: flex; align-items: center; gap: 10px; padding: 8px 10px; border-radius: 12px; background: var(--raised); }
</style>
