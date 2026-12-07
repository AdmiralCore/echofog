<script>
  // The devices of the account and linking a new one (MULTIDEVICE-2B3): paste what the new device shows, type its six digits, say yes.
  import { onMount } from 'svelte';
  import { App, errText } from '../api.js';
  import { t } from '../i18n/index.js';
  import { deviceRows, looksLikeInvitation } from '../devices.js';
  import { onPhone } from '../platform.js';
  import Icon from './ui/Icon.svelte';

  let rows = [];
  let text = '';
  let scanned = false;
  let typed = ''; // the six digits read on the new device
  let password = '';
  let busy = false;
  let error = '';
  let notice = '';
  let revoking = ''; // the id of the device whose removal waits for a yes
  $: mayRevoke = rows.some((d) => d.this && d.primary);
  let canTakeOver = false; // the old primary device is gone: this one may take the account over
  let asking = false; // the takeover waits for a yes
  let takePassword = '';

  async function takeOver() {
    error = notice = '';
    busy = true;
    try {
      // the phone has no app password: its host asks the system who holds it
      await App.TakeOverAccount(takePassword);
      notice = $t('devices.takenOver');
      asking = false;
      takePassword = '';
      await load();
    } catch (e) {
      error = /wrong app password|Неверный пароль приложения/i.test(errText(e))
        ? $t('remember.wrongPassword')
        : $t('devices.failed', { text: errText(e) });
    } finally {
      busy = false;
    }
  }

  async function revoke(id) {
    error = notice = '';
    busy = true;
    try {
      await App.RevokeDevice(id);
      notice = $t('devices.revoked');
      revoking = '';
      await load();
    } catch (e) {
      error = $t('devices.failed', { text: errText(e) });
    } finally {
      busy = false;
    }
  }

  const load = async () => {
    try {
      rows = deviceRows(await App.GetDevices());
      canTakeOver = !!(await App.GetDeviceState())?.canTakeOver;
    } catch (e) { error = $t('devices.failed', { text: errText(e) }); }
  };
  onMount(load);

  async function scan() {
    error = notice = '';
    busy = true;
    try {
      await App.LinkDeviceScan(text.trim());
      scanned = true;
    } catch (e) {
      error = $t('devices.failed', { text: errText(e) });
    } finally {
      busy = false;
    }
  }

  async function decide(yes) {
    error = notice = '';
    busy = true;
    try {
      // the phone has no app password; the desktop asks it again for a yes
      await App.LinkDeviceConfirm(yes, typed, password);
      notice = yes ? $t('devices.done') : $t('devices.cancelled');
      text = typed = password = '';
      scanned = false;
      await load();
    } catch (e) {
      // A failed send keeps the invitation: the same code can be confirmed again.
      error = /wrong app password|Неверный пароль приложения/i.test(errText(e))
        ? $t('remember.wrongPassword')
        : /digits don.t match|Цифры не совпадают/i.test(errText(e))
        ? $t('devices.wrongCode')
        : $t('devices.failed', { text: errText(e) });
    } finally {
      busy = false;
    }
  }
</script>

<div class="card stack">
  <div class="card-head">
    <span class="ico"><Icon name="settings" size={19} /></span>
    <div class="grow">
      <h2>{$t('devices.title')}</h2>
      <p class="small muted">{$t('devices.hint')}</p>
    </div>
  </div>
  {#if rows.length === 0}
    <p class="small faint">{$t('devices.empty')}</p>
  {:else}
    <ul class="stack">
      {#each rows as d}
        <li class="row">
          <span class="grow">{d.label || $t('devices.unnamed')} <span class="small muted">· {d.this ? $t('devices.this') : $t('devices.other')}</span></span>
          <span class="small faint">{d.primary ? $t('devices.primary') : $t('devices.readonly')}</span>
          {#if mayRevoke && !d.this && d.id}
            <button on:click={() => (revoking = d.id)} disabled={busy}>{$t('devices.revoke')}</button>
          {/if}
        </li>
        {#if revoking && revoking === d.id}
          <li class="stack">
            <p class="small error">{$t('devices.revokeAsk')}</p>
            <div class="row">
              <button class="primary" on:click={() => revoke(d.id)} disabled={busy}>{$t('devices.revokeYes')}</button>
              <button on:click={() => (revoking = '')} disabled={busy}>{$t('devices.revokeNo')}</button>
            </div>
          </li>
        {/if}
      {/each}
    </ul>
  {/if}
  {#if canTakeOver}
    {#if !asking}
      <div class="row"><button on:click={() => (asking = true)} disabled={busy}>{$t('devices.takeOver')}</button></div>
    {:else}
      <p class="small error">{$t('devices.takeOverWarn')}</p>
      {#if !onPhone()}
        <label class="small" for="take-password">{$t('devices.password')}</label>
        <input id="take-password" type="password" autocomplete="current-password" bind:value={takePassword} disabled={busy} />
      {/if}
      <div class="row">
        <button class="primary" on:click={takeOver} disabled={busy || (!onPhone() && !takePassword)}>{$t('devices.takeOverYes')}</button>
        <button on:click={() => { asking = false; takePassword = ''; }} disabled={busy}>{$t('devices.revokeNo')}</button>
      </div>
    {/if}
  {/if}
  <h3>{$t('devices.link')}</h3>
  {#if !onPhone()}<p class="small muted">{$t('devices.linkHint')}</p>{/if}
  {#if !scanned}
    <textarea rows="3" bind:value={text} placeholder={$t('devices.paste')} aria-label={$t('devices.paste')} disabled={busy}></textarea>
    <div class="row"><button class="primary" on:click={scan} disabled={busy || !looksLikeInvitation(text)}>{$t('devices.next')}</button></div>
  {:else}
    <p class="warn error"><strong>{$t('devices.warn')}</strong></p>
    <label class="small" for="link-code">{$t('devices.compare')}</label>
    <input id="link-code" class="code" inputmode="numeric" autocomplete="off" maxlength="7" bind:value={typed} disabled={busy} />
    {#if !onPhone()}
      <label class="small" for="link-password">{$t('devices.password')}</label>
      <input id="link-password" type="password" autocomplete="current-password" bind:value={password} disabled={busy} />
    {/if}
    <div class="row">
      <button class="primary" on:click={() => decide(true)} disabled={busy || typed.replace(/\D/g, '').length !== 6 || (!onPhone() && !password)}>{$t('devices.yes')}</button>
      <button on:click={() => decide(false)} disabled={busy}>{$t('devices.no')}</button>
    </div>
  {/if}
  {#if error}<p class="small error">{error}</p>{/if}
  {#if notice}<p class="small ok">{notice}</p>{/if}
</div>

<style>
  .code { font-size: 1.8rem; letter-spacing: 0.1em; }
  .warn { font-size: 1.15rem; }
</style>
