<script>
  // Who may use the exit of this computer (T10.9) and how its link reaches people (EXIT-SHARE-1):
  // the link in both forms, copying it whole, the QR code, sharing it with a contact, the term of the
  // open access and a new link in place of a revoked one. Nothing of this is written to the log: a
  // link or an ID there would end up in a bug report.
  import { onDestroy, createEventDispatcher } from 'svelte';
  import QRCode from 'qrcode';
  import { App, errText, copy } from '../api.js';
  import { when } from '../format.js';
  import { t, lang } from '../i18n/index.js';
  import { contactName } from '../labels.js';
  import { ask } from '../stores/dialog.js';
  import { toast } from '../stores/toast.js';
  import { EXIT_FORM_APP, EXIT_FORM_WEB, QR_FILE, exitLinkValue, shareLinkValue, shareMessage } from '../exitshare.js';
  import Button from './ui/Button.svelte';
  import IconButton from './ui/IconButton.svelte';
  import Input from './ui/Input.svelte';
  import Badge from './ui/Badge.svelte';

  export let access = null;
  export let enabled = false;
  export let contacts = [];

  const dispatch = createEventDispatcher();
  let busy = '';
  let error = '';
  let minutes = 60;
  let labels = {};
  let form = EXIT_FORM_WEB;
  let copied = false;
  let copyTimer;
  let showQR = false;
  let qr = '';
  let shareOpen = false;
  let contactId = '';
  let shareBusy = false;

  const run = async (key, fn) => {
    busy = key;
    error = '';
    try {
      await fn();
      dispatch('change');
    } catch (e) {
      error = errText(e);
    } finally {
      busy = '';
    }
  };

  const short = (id) => id.slice(0, 8);
  $: open = access && access.anyUntil > 0;
  $: link = enabled ? exitLinkValue(access, form) : '';
  $: canSystemShare = typeof navigator !== 'undefined' && !!navigator.share;

  async function copyLink() {
    if (!enabled) return;
    error = '';
    try {
      const info = await App.GetExitLink();
      const value = exitLinkValue(info, form);
      if (!value) return;
      if (!(await copy(value))) {
        toast({ kind: 'error', message: $t('proxy.xs.copyFailed') });
        return;
      }
      copied = true;
      clearTimeout(copyTimer);
      copyTimer = setTimeout(() => (copied = false), 2000);
      toast({ kind: 'success', message: $t('proxy.xs.copied') });
    } catch (e) {
      error = errText(e);
    }
  }

  async function toggleQR() {
    showQR = !showQR;
    if (!showQR || !enabled) return;
    error = '';
    try {
      const info = await App.GetExitLink();
      const value = exitLinkValue(info, form);
      qr = value ? await QRCode.toDataURL(value, { margin: 2, width: 320, color: { dark: '#000000', light: '#ffffff' } }) : '';
    } catch (e) {
      error = errText(e);
    }
  }

  async function saveQR() {
    if (!qr) return;
    error = '';
    try {
      const png = qr.split(',')[1] || '';
      const path = await App.SaveExitQR(QR_FILE, png);
      if (path) toast({ kind: 'success', message: $t('proxy.xs.qrSaved') });
    } catch (e) {
      error = errText(e);
    }
  }

  function toggleShare() {
    shareOpen = !shareOpen;
    error = '';
  }

  const contactKey = (c) => c.pub_key || c.pubKey || c.peer_id || '';

  async function sendToContact() {
    if (!enabled || !contactId) return;
    error = '';
    shareBusy = true;
    try {
      const contact = contacts.find((c) => contactKey(c) === contactId);
      if (!contact) return;
      const info = await App.GetExitLink();
      const value = shareLinkValue(info, form);
      if (!value) return;
      await App.SendMessage(contactKey(contact), shareMessage(value, $t('proxy.xs.shareWarn')));
      const name = contactName(contact.alias, $t) || short(contact.peer_id || contactId);
      toast({ kind: 'success', message: $t('proxy.xs.shareSent', { name }) });
      shareOpen = false;
    } catch (e) {
      error = errText(e);
    } finally {
      shareBusy = false;
    }
  }

  async function shareSystem() {
    if (!enabled) return;
    if (!canSystemShare) return copyLink();
    error = '';
    try {
      const info = await App.GetExitLink();
      const value = shareLinkValue(info, form);
      if (!value) return;
      await navigator.share({ title: $t('proxy.xs.shareTitle'), text: shareMessage(value, $t('proxy.xs.shareWarn')) });
    } catch (_) { /* the user closed the system sheet */ }
  }

  async function revokeLink() {
    if (!enabled) return;
    if (!(await ask({ message: $t('proxy.xs.revokeConfirm'), confirm: $t('proxy.xs.revoke'), danger: true }))) return;
    showQR = false;
    busy = 'revoke';
    error = '';
    try {
      await App.SharingNewLink();
      toast({ kind: 'success', message: $t('proxy.xs.issued') });
      dispatch('change');
    } catch (e) {
      error = errText(e);
    } finally {
      busy = '';
    }
  }

  onDestroy(() => clearTimeout(copyTimer));
</script>

{#if access}
  <div class="sub stack" data-testid="exit-access">
    <div class="eyebrow">{$t('proxy.xs.link')}</div>
    {#if !enabled}
      <p class="small muted">{$t('proxy.xs.offHint')}</p>
    {/if}
    {#if enabled && link}
      <div class="linkbox">
        <code class="mono grow small ellipsis">{link}</code>
        <IconButton icon={copied ? 'check' : 'copy'} size="sm" label={$t('proxy.xs.copy')} on:click={copyLink} disabled={!enabled} />
        <IconButton icon="qr" size="sm" label={$t('proxy.xs.qr')} pressed={showQR} on:click={toggleQR} disabled={!enabled} />
        <Button size="sm" on:click={toggleShare} disabled={!enabled}>{$t('proxy.xs.share')}</Button>
      </div>
      <div class="seg" role="radiogroup" aria-label={$t('proxy.xs.form')}>
        <button role="radio" aria-checked={form === EXIT_FORM_WEB} class:active={form === EXIT_FORM_WEB} disabled={!enabled} on:click={() => (form = EXIT_FORM_WEB)}>{$t('proxy.xs.formWeb')}</button>
        <button role="radio" aria-checked={form === EXIT_FORM_APP} class:active={form === EXIT_FORM_APP} disabled={!enabled} on:click={() => (form = EXIT_FORM_APP)}>{$t('proxy.xs.formApp')}</button>
      </div>
      <p class="small faint">{$t(form === EXIT_FORM_WEB ? 'proxy.xs.webNote' : 'proxy.xs.appNote')}</p>

      {#if showQR && qr}
        <div class="qrwin">
          <img class="qr" src={qr} alt={$t('proxy.xs.qrAlt')} width="320" height="320" />
          <div class="grow stack">
            <b>{$t('proxy.xs.qrTitle')}</b>
            <p class="small muted">{$t(form === EXIT_FORM_WEB ? 'proxy.xs.qrHint' : 'proxy.xs.qrHintApp')}</p>
            <div class="row wrap">
              <Button size="sm" icon="download" on:click={saveQR}>{$t('proxy.xs.saveQr')}</Button>
              <Button size="sm" variant="ghost" on:click={() => (showQR = false)}>{$t('common.close')}</Button>
            </div>
          </div>
        </div>
      {/if}

      {#if shareOpen}
        <div class="sharewin stack">
          <b>{$t('proxy.xs.shareTitle')}</b>
          <p class="small notice warn">{$t('proxy.xs.shareWarn')}</p>
          {#if contacts.length}
            <div class="row wrap">
              <label class="contact">
                <span class="small faint">{$t('proxy.xs.shareTo')}</span>
                <select bind:value={contactId}>
                  {#each contacts as c}
                    <option value={contactKey(c)}>{contactName(c.alias, $t) || short(c.peer_id || contactKey(c))}</option>
                  {/each}
                </select>
              </label>
              <Button size="sm" variant="primary" on:click={sendToContact} disabled={!contactId || shareBusy} loading={shareBusy}>{$t('proxy.xs.shareSend')}</Button>
            </div>
          {:else}
            <p class="small faint">{$t('proxy.xs.shareNoContacts')}</p>
          {/if}
          <div class="row wrap">
            {#if canSystemShare}<Button size="sm" on:click={shareSystem}>{$t('proxy.xs.shareSystem')}</Button>{/if}
            <Button size="sm" on:click={copyLink}>{$t('proxy.xs.shareCopy')}</Button>
          </div>
        </div>
      {/if}
    {/if}

    <p class="small muted">{open ? $t('proxy.xs.until', { when: when(access.anyUntil, $lang) }) : $t('proxy.xs.termClosed')}</p>

    <div class="eyebrow">{$t('proxy.xs.open')}</div>
    {#if open}
      <div class="line">
        <Button size="sm" variant="danger" disabled={!enabled || !!busy} on:click={() => run('close', () => App.SharingCloseOpen())}>{$t('proxy.xs.close')}</Button>
      </div>
    {:else}
      <p class="small muted">{$t('proxy.xs.openHint')}</p>
      <div class="line wrap">
        <div class="mins"><Input type="number" size="sm" label={$t('proxy.xs.minutes')} min="1" max="10080" bind:value={minutes} /></div>
        <Button size="sm" disabled={!enabled || !!busy} loading={busy === 'open'} on:click={() => run('open', () => App.SharingOpenFor(Math.round(Number(minutes) || 0)))}>{$t('proxy.xs.openFor')}</Button>
      </div>
    {/if}

    <div class="line wrap">
      <span class="small faint grow">{$t('proxy.xs.revokeHint')}</span>
      <Button size="sm" variant="danger" disabled={!enabled || !!busy || busy === 'revoke'} on:click={revokeLink}>{$t('proxy.xs.revoke')}</Button>
    </div>

    <div class="eyebrow">{$t('proxy.xa.connected')}</div>
    {#each access.clients || [] as c (c.id)}
      <div class="line">
        <span class="grow">{c.label || (c.byLink ? $t('proxy.xa.byLink') : short(c.id))}</span>
        <Badge>{$t('proxy.xa.streams', { n: c.streams })}</Badge>
      </div>
    {:else}
      <p class="small faint">{$t('proxy.xa.nobody')}</p>
    {/each}

    {#if (access.waiting || []).length}
      <div class="eyebrow">{$t('proxy.xa.waiting')}</div>
      <p class="small muted">{$t('proxy.xa.waitingHint')}</p>
      {#each access.waiting as w (w.id)}
        <div class="line wrap">
          <span class="mono">{short(w.id)}</span>
          <span class="faint small grow">{$t('proxy.xa.tried', { n: w.tries, when: when(w.last, $lang) })}</span>
          <div class="name"><Input size="sm" aria-label={$t('proxy.xa.name')} placeholder={$t('proxy.xa.name')} bind:value={labels[w.id]} maxlength="64" /></div>
          <Button size="sm" variant="primary" disabled={!!busy} on:click={() => run('ok' + w.id, () => App.SharingApprove(w.id, labels[w.id] || ''))}>{$t('proxy.xa.approve')}</Button>
          <Button size="sm" disabled={!!busy} on:click={() => run('no' + w.id, () => App.SharingReject(w.id))}>{$t('proxy.xa.reject')}</Button>
        </div>
      {/each}
    {/if}

    {#if (access.confirmed || []).length}
      <div class="eyebrow">{$t('proxy.xa.confirmed')}</div>
      {#each access.confirmed as k (k.id)}
        <div class="line">
          <span class="grow">{k.label || short(k.id)}</span>
          <Button size="sm" disabled={!!busy} on:click={() => run('rv' + k.id, () => App.SharingRevoke(k.id))}>{$t('proxy.xa.revoke')}</Button>
        </div>
      {/each}
    {/if}

    {#if error}<p class="small error" role="alert">{error}</p>{/if}
  </div>
{/if}

<style>
  .line { display: flex; align-items: center; gap: var(--sp-2); min-height: 32px; font-size: var(--fs-sm); }
  .line.wrap { flex-wrap: wrap; }
  .line .grow { flex: 1 1 auto; min-width: 0; }
  .linkbox { display: flex; align-items: center; gap: var(--sp-2); padding: var(--sp-2) var(--sp-3); border: 1px solid var(--border); border-radius: var(--r-md); background: var(--surface-1); }
  .name { width: 9rem; }
  .mins { width: 8rem; }
  .ellipsis { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .seg { display: inline-flex; gap: 2px; padding: 2px; border-radius: var(--r-md); background: var(--surface-2); align-self: flex-start; }
  .seg button { padding: 4px 10px; border: none; border-radius: var(--r-sm); background: transparent; color: var(--muted); font: inherit; font-size: var(--fs-xs); cursor: pointer; }
  .seg button.active { background: var(--surface-1); color: var(--text); box-shadow: var(--shadow-sm); }
  .qrwin { display: flex; gap: var(--sp-3); padding: var(--sp-3); border: 1px solid var(--border); border-radius: var(--r-lg); background: var(--surface-1); align-items: flex-start; }
  .qr { border-radius: var(--r-md); background: #fff; padding: 6px; width: 160px; height: 160px; flex: none; }
  .sharewin { padding: var(--sp-3); border: 1px solid var(--border); border-radius: var(--r-lg); background: var(--surface-1); }
  .contact { display: flex; flex-direction: column; gap: 2px; flex: 1 1 12rem; }
  @media (max-width: 560px) { .qrwin { flex-direction: column; } }
</style>
