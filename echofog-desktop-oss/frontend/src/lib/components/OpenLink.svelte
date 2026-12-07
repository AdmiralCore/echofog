<script>
  // "Open an EchoFog link": takes any link the app knows (see lib/links.js), says what it is and
  // offers what can be done with it. Opened with Ctrl+L, by pasting a link anywhere outside a text
  // field, from the menus, or by a clicked echofog:// link that started or reached the app.
  import { withEntryConsent } from '../stores/entryconsent.js';
  import { onPhone } from '../platform.js';
  import { backLayer } from '../back.js';
  import { tick, onDestroy } from 'svelte';
  import { veil, popOrigin, anchorNow } from '../motion.js';
  import { App, errText } from '../api.js';
  import { openLink, classifyLink, linkCard, linkProblem } from '../links.js';
  import { addContact, joinGroup, loadChats, openChat } from '../stores/chats.js';
  import { showPaid } from '../stores/protocol.js';
  import { isV2 } from '../stores/protocol.js';
  import { view } from '../stores/nav.js';
  import { features } from '../features.js'; // the "use as exit" actions are the VPN's: hidden with it (UI-HIDE-1)
  import { t } from '../i18n/index.js';
  import Icon from './ui/Icon.svelte';

  let text = '';
  let input;
  let name = '';
  let busy = '';
  let error = '';
  let done = '';
  let invite = null; // what the core read from an echofog://join link

  $: if ($openLink) start($openLink.text, $openLink.file);
  async function start(initial, chosen) {
    text = initial || '';
    if (chosen) { file = chosen; filePass = ''; }
    name = '';
    error = '';
    done = '';
    await tick();
    input?.focus();
    if (!text) input?.select();
  }
  const close = () => openLink.set(null);

  $: link = classifyLink(text);
  $: problem = linkProblem(text); // 'damaged', 'long', 'foreign' or 'unknown': the dialog says which
  $: readInvite(link && link.kind === 'join' ? link.text : '');
  async function readInvite(s) {
    invite = null;
    if (!s) return;
    try {
      const info = await App.ParseInvite(s);
      if (link && s === link.text) invite = info; // the link as read (the https form, a "/" taken off)
    } catch (err) {
      const msg = errText(err);
      const net = /network "([^"]*)"/.exec(msg);
      error = /newer version/.test(msg) ? $t('access.tooNew') : net ? $t('access.otherNet', { net: net[1] }) : msg;
    }
  }
  $: if (link?.kind === 'contact' && !name && link.name) name = link.name;
  let group = null; // what the invitation says about its group
  $: readGroup(link && link.kind === 'group' ? link.text : '');
  async function readGroup(s) {
    group = null;
    if (!s) return;
    try {
      const p = await App.InspectGroupInvite(s);
      if (link && s === link.text) group = p;
    } catch (_) { /* an older core: the plain note */ }
  }
  // what the link is: a person's, a node's, an old one (see linkCard)
  $: card = linkCard(link, invite, $isV2);
  $: peerId = link?.peerId || invite?.peerId || '';

  async function act(id, fn, then) {
    busy = id;
    error = '';
    done = '';
    try {
      await fn();
      if (then) then();
    } catch (err) {
      const msg = errText(err);
      error = /no cover site|across the border over noise/.test(msg) ? $t('proxy.noCover') : msg;
    } finally {
      busy = '';
    }
  }
  // the link as read, not the text around it: the core takes the bare link
  const useAsExit = () => act('exit', () => withEntryConsent(link.text, () => App.StartVPNVia(link.text)), () => { view.set('proxy'); close(); });
  const joinHidden = () => act('join', () => withEntryConsent(link.text, () => App.JoinInvite(link.text)), () => (done = $t('links.joined')));
  // adding a relay is a v1 action: on protocol 2 the button is absent and a stale click does nothing
  const addRelay = () => ($showPaid ? act('relay', () => App.AddRelay(link.text), () => (done = $t('links.relayAdded'))) : undefined);
  const addBootstrap = () => act('boot', () => App.AddBootstrapNode(link.text), () => (done = $t('links.bootAdded')));
  // protocol 2 adds a person by the link itself, protocol 1 by the key
  const addPerson = () => act('contact', () => addContact(card === 'person' ? link.text : link.key, name.trim()), () => { view.set('chats'); close(); });
  const joinTheGroup = () => act('group', () => joinGroup(link.text), () => { view.set('chats'); close(); });

  // a group's file (.fogzip): its invitation and history, sealed with a password told apart
  let file = '';
  let filePass = '';
  async function pickFile() {
    error = '';
    try {
      const p = await App.GroupFilePick();
      if (p) { file = p; filePass = ''; }
    } catch (err) { error = errText(err); }
  }
  let fileGroup = '';
  const openFile = () => act('file', async () => {
    const info = await App.GroupFileOpen(file, filePass);
    fileGroup = info.group.id;
    await loadChats();
  }, async () => { view.set('chats'); close(); file = ''; await openChat('g:' + fileGroup); });
  const fileName = (p) => p.split(/[\\/]/).pop();

  function onKey(e) {
    if (!$openLink) return;
    if (e.key === 'Escape') { e.preventDefault(); close(); }
  }
  const short = (id) => (id ? id.slice(0, 8) + '…' + id.slice(-4) : '');
  // the host and port of a node line: the key in it (mask=) is never shown
  const entryHost = (s) => { try { return new URL(s).host; } catch (_) { return ''; } };

  const back = backLayer(close);
  $: back.set(!!$openLink);
  onDestroy(back.destroy);
</script>

<svelte:window on:keydown={onKey} />

{#if $openLink}
  <!-- svelte-ignore a11y-click-events-have-key-events a11y-no-static-element-interactions -->
  <div class="backdrop" transition:veil on:click|self={close}>
    <div class="dlg" role="dialog" aria-modal="true" aria-labelledby="ol-title" transition:popOrigin={{ anchor: anchorNow() }}>
      <div class="head">
        <span class="ico"><Icon name="link" size={18} /></span>
        <h3 id="ol-title" class="grow">{$t('links.title')}</h3>
        <button class="icon tiny" aria-label={$t('common.close')} on:click={close}><Icon name="close" size={15} stroke={2.2} /></button>
      </div>

      <textarea bind:this={input} bind:value={text} rows="3" spellcheck="false" placeholder={$t('links.placeholder')} on:input={() => { error = ''; done = ''; }} />

      {#if text.trim() && !link}
        <p class="small error">{$t(problem === 'damaged' ? 'links.damaged' : problem === 'long' ? 'links.tooLong' : problem === 'foreign' ? 'links.foreign' : 'links.unknown')}</p>
      {:else if link}
        <div class="what">
          {#if card === 'reading' && !error}
            <span class="small faint">{$t('links.reading')}</span>
          {:else if card === 'device'}
            <span class="small error">{$t('links.deviceWarn')}</span>
          {:else if card === 'old'}
            <span class="small">{$t('chats.err.keyNeedsLink')}</span>
          {:else if card === 'hidden'}
            <b>{$t('links.kind.hidden')}</b>
            <span class="small faint">{$t('links.hiddenNote')} · <span class="mono">{short(peerId)}</span></span>
          {:else if card === 'server' || card === 'node'}
            <b>{card === 'server' ? $t('links.kind.server') : $t('links.kind.node')}</b>
            <span class="small faint">
              <span class="mono">{short(peerId)}</span>
              {#if invite?.sni}{' · '}{$t('links.cover', { sni: invite.sni })}{/if}
              {#if invite?.relays}{' · '}{$t('links.viaRelay', { n: invite.relays })}{/if}
            </span>
          {:else if link.kind === 'entry'}
            <b>{$t('links.entryAsk')}</b>
            <span class="small faint">{$t('links.kind.entry')} · <span class="mono">{entryHost(link.text)}</span></span>
          {:else if card === 'contact' || card === 'person'}
            <b>{$t('links.kind.contact')}</b>
            <span class="small faint mono">{short(card === 'person' ? peerId : link.key)}</span>
          {:else if card === 'group'}
            <b>{group ? group.title : $t('links.kind.group')}</b>
            <span class="small faint">{#if group}{$t('chats.invCard.' + group.kind)}{#if group.members}{' · '}{$t('chats.members', { n: group.members })}{/if}{#if group.approval}{' · '}{$t('chats.inv.withApproval')}{/if}{#if group.expired}{' · '}{$t('chats.invCard.expired')}{/if}{:else}{$t('links.groupNote')}{/if}</span>
          {/if}
        </div>

        <div class="actions">
          {#if card === 'hidden'}
            <button class="primary" disabled={!!busy} on:click={joinHidden}>{#if busy === 'join'}<span class="spinner light"></span>{/if}{$t('links.join')}</button>
            {#if $features.vpn}<button disabled={!!busy} on:click={useAsExit}>{#if busy === 'exit'}<span class="spinner"></span>{/if}{$t('links.joinAndVpn')}</button>{/if}
          {:else if card === 'server' || card === 'node'}
            {#if $features.vpn}<button class="primary" disabled={!!busy} on:click={useAsExit}>{#if busy === 'exit'}<span class="spinner light"></span>{/if}<Icon name="shield" size={16} /> {$t('links.useAsExit')}</button>{/if}
            {#if $showPaid}
              <button disabled={!!busy} on:click={addRelay}>{#if busy === 'relay'}<span class="spinner"></span>{/if}<Icon name="relay" size={16} /> {$t('links.addRelay')}</button>
            {:else}
              <span class="small faint">{$t('links.relayUnavailableV2')}</span>
            {/if}
            <button disabled={!!busy} on:click={addBootstrap}>{#if busy === 'boot'}<span class="spinner"></span>{/if}<Icon name="globe" size={16} /> {$t('links.addBootstrap')}</button>
          {:else if link.kind === 'entry'}
            <button class="primary" disabled={!!busy} on:click={() => act('entry', () => App.AddBootstrapNode(link.text), () => (done = $t('links.bootAdded')))}>{#if busy === 'entry'}<span class="spinner light"></span>{/if}<Icon name="globe" size={16} /> {$t('links.addEntry')}</button>
          {:else if card === 'contact' || card === 'person'}
            <input bind:value={name} maxlength="64" placeholder={$t('links.contactName')} on:keydown={(e) => e.key === 'Enter' && name.trim() && addPerson()} />
            <button class="primary" disabled={!!busy || !name.trim()} on:click={addPerson}>{#if busy === 'contact'}<span class="spinner light"></span>{/if}<Icon name="userPlus" size={16} /> {$t('links.addContact')}</button>
            {#if card === 'person' && $features.vpn}<button disabled={!!busy} on:click={useAsExit}>{#if busy === 'exit'}<span class="spinner"></span>{/if}<Icon name="shield" size={16} /> {$t(invite?.private ? 'links.joinAndVpn' : 'links.useAsExit')}</button>{/if}
          {:else if card === 'group'}
            <button class="primary" disabled={!!busy || group?.expired || group?.joined} on:click={joinTheGroup}>{#if busy === 'group'}<span class="spinner light"></span>{/if}<Icon name="users" size={16} /> {$t('links.joinGroup')}</button>
          {/if}
        </div>
      {/if}

      <div class="file-row">
        {#if file}
          <span class="small grow mono clip" title={file}><Icon name="file" size={13} /> {fileName(file)}</span>
          <input type="password" bind:value={filePass} placeholder={$t('links.filePass')} on:keydown={(e) => e.key === 'Enter' && openFile()} />
          <button class="primary" disabled={!!busy} on:click={openFile}>{#if busy === 'file'}<span class="spinner light"></span>{/if}{$t('links.fileOpen')}</button>
        {:else if !onPhone()}
          <button class="ghost small with-icon" on:click={pickFile}><Icon name="folder" size={14} /> {$t('links.filePick')}</button>
        {/if}
      </div>

      {#if error}<p class="small error">{error}</p>{/if}
      {#if done}<p class="small ok"><Icon name="check" size={14} stroke={2.4} /> {done}</p>{/if}
      {#if !onPhone()}<p class="small faint hint">{$t('links.hint')}</p>{/if}
    </div>
  </div>
{/if}

<style>
  .backdrop { position: fixed; inset: 0; z-index: 10001; display: grid; place-items: center; padding: 16px; background: var(--scrim); }
  .dlg {
    width: min(480px, 100%); display: flex; flex-direction: column; gap: 12px; padding: 18px;
    border-radius: var(--r-xl); background: var(--surface-1); border: 1px solid var(--border-strong); box-shadow: var(--shadow-xl);
  }
  .head { display: flex; align-items: center; gap: 10px; }
  .head h3 { margin: 0; font-size: var(--fs-lg); }
  .ico { width: 32px; height: 32px; border-radius: var(--r-lg); display: grid; place-items: center; background: var(--accent-soft); color: var(--accent-fg); flex: none; }
  .icon.tiny { width: var(--ctl-sm); height: var(--ctl-sm); border-radius: var(--r-md); }
  textarea { resize: none; font-family: var(--mono, ui-monospace, monospace); font-size: var(--fs-sm); line-height: var(--lh-sm); word-break: break-all; }
  .what { display: flex; flex-direction: column; gap: 2px; padding: 10px 12px; border-radius: var(--r-lg); background: var(--surface-2); }
  .actions { display: flex; flex-wrap: wrap; gap: 8px; }
  .file-row { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .file-row input { flex: 1; min-width: 140px; }
  .file-row .clip { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 220px; }
  .actions button { display: inline-flex; align-items: center; gap: 7px; }
  .actions input { flex: 1; min-width: 160px; }
  .ok { color: var(--ok-fg); display: flex; align-items: center; gap: 6px; margin: 0; }
  .error { margin: 0; }
  .hint { margin: 0; line-height: 1.4; }
</style>
