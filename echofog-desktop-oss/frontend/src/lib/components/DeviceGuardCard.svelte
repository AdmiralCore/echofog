<script>
  // Auto-lock and hiding the window from capture (SEC-REST-1). Stronger protection is saved at once; weaker asks the
  // app password, which the Go side checks.
  import { onMount } from 'svelte';
  import { App, errText } from '../api.js';
  import Icon from './ui/Icon.svelte';
  import { t } from '../i18n/index.js';

  const CHOICES = [0, 1, 5, 10, 15, 30, 60];
  let saved = null; // what the Go side keeps (DeviceGuard)
  let g = null; // the form
  let password = '';
  let busy = false;
  let error = '';
  let notice = '';
  let remembered = false; // the profile opens without its password: idle does not lock it (SEC-REST-1c)

  async function load() {
    try {
      saved = await App.GetDeviceGuard();
      g = { ...saved };
    } catch (err) {
      error = errText(err);
    }
    try {
      remembered = !!(await App.GetRememberedUnlock())?.enabled;
    } catch (_) {
      remembered = false;
    }
  }

  function weaker(cur, next) {
    const later = cur.autoLockMinutes !== 0 && (next.autoLockMinutes === 0 || next.autoLockMinutes > cur.autoLockMinutes);
    return later || (cur.lockOnSystemLock && !next.lockOnSystemLock) || (cur.hideFromCapture && !next.hideFromCapture);
  }

  $: needsPassword = saved && g && weaker(saved, g);

  // a stronger setting is saved as soon as it is picked; a weaker one waits for the password
  function picked() {
    error = notice = '';
    g = { ...g, autoLockMinutes: Number(g.autoLockMinutes) };
    if (!weaker(saved, g)) save();
  }

  async function save() {
    busy = true;
    error = notice = '';
    try {
      await App.SetDeviceGuard({ ...g, autoLockMinutes: Number(g.autoLockMinutes) }, password);
      password = '';
      notice = $t('settings.savedNow');
      await load();
    } catch (err) {
      error = /wrong app password/i.test(errText(err)) ? $t('remember.wrongPassword') : errText(err);
      if (!needsPassword) g = { ...saved }; // a refused change does not stay on the screen as if saved
    } finally {
      busy = false;
    }
  }

  onMount(load);
</script>

{#if g}
  <div class="card stack">
    <div class="card-head">
      <span class="ico"><Icon name="lock" size={19} /></span>
      <div class="grow">
        <h2>{$t('devguard.title')}</h2>
        <p class="small muted">{$t('devguard.hint')}</p>
      </div>
    </div>
    <label class="row">
      <span class="grow">{$t('devguard.after')}<span class="small muted block">{$t('devguard.callNote')}</span></span>
      <select bind:value={g.autoLockMinutes} on:change={picked} disabled={busy} aria-label={$t('devguard.after')}>
        {#each CHOICES as m}
          <option value={m}>{m === 0 ? $t('devguard.never') : $t('devguard.min', { n: m })}</option>
        {/each}
      </select>
    </label>
    {#if remembered}<p class="small warn" role="status">{$t('devguard.rememberedNote')}</p>{/if}
    <label class="row">
      <input type="checkbox" bind:checked={g.lockOnSystemLock} on:change={picked} disabled={busy} />
      <span class="grow">{$t('devguard.system')}</span>
    </label>
    <label class="row opt">
      <input type="checkbox" bind:checked={g.hideFromCapture} on:change={picked} disabled={busy} />
      <span class="grow">{$t('devguard.capture')}<span class="small muted block">{$t('devguard.captureHint')}</span></span>
    </label>
    {#if needsPassword}
      <form class="row" on:submit|preventDefault={save}>
        <input class="grow" type="password" bind:value={password} placeholder={$t('devguard.password')} aria-label={$t('devguard.password')} autocomplete="off" />
        <button class="primary" type="submit" disabled={busy || !password}>{$t('common.save')}</button>
      </form>
      <p class="small faint">{$t('devguard.passwordWhy')}</p>
    {/if}
    <p class="small faint">{$t('devguard.attempts')}</p>
    {#if error}<p class="small error">{error}</p>{/if}
    {#if notice}<p class="small ok">{notice}</p>{/if}
  </div>
{/if}

<style>
  .opt { align-items: flex-start; }
  .opt input { margin-top: 3px; }
  .block { display: block; margin-top: 2px; }
</style>
