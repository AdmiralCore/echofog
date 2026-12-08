<script>
  // The new device before it has an account (MULTIDEVICE-2B-4): a password for the new profile, then the code of the invitation
  // (QR and text), the six digits to compare, and the end: the profile is made from what the main device sends.
  import { onDestroy } from 'svelte';
  import QRCode from 'qrcode';
  import { App, errText } from '../api.js';
  import { t, lang } from '../i18n/index.js';
  import { COUNTRY_CODES } from '../country.js';
  import Select from './ui/Select.svelte';
  import { enterLinked } from '../stores/session.js';
  import { POLL_MS, codeText, linkCountryOk, linkPasswordOk, linkProblem, linkStep } from '../linkguest.js';
  import Button from './ui/Button.svelte';
  import Input from './ui/Input.svelte';

  let password = '';
  let confirm = '';
  // never filled in for the person: a wrong country picks another country's ways of connecting
  let country = '';
  let invitation = '';
  let qr = '';
  let state = null; // what the core answered last
  let busy = false;
  let error = '';
  let copied = false;
  let matched = false;
  let timer = null;

  $: names = new Intl.DisplayNames([$lang || 'en'], { type: 'region' });
  $: countries = [{ value: '', label: $t('linkguest.countryNeeded'), disabled: true },
    ...COUNTRY_CODES.map((cc) => ({ value: cc, label: cc + ' — ' + (names.of(cc) || cc) }))];

  $: step = invitation ? linkStep(state) : 'ask';

  const stop = () => { if (timer) clearInterval(timer); timer = null; };
  onDestroy(() => { stop(); if (invitation && !(state && state.done)) App.LinkGuestCancel().catch(() => {}); });

  const fail = (e) => {
    stop();
    invitation = qr = '';
    matched = false;
    error = linkProblem(e) === 'expired' ? $t('linkguest.expired') : $t('linkguest.failed', { text: errText(e) });
  };

  async function poll() {
    try {
      state = await App.LinkGuestState();
      if (state.done) stop();
    } catch (e) {
      fail(e);
    }
  }

  async function start() {
    error = '';
    busy = true;
    try {
      invitation = await App.LinkGuestStart(password, country);
      qr = await QRCode.toDataURL(invitation, { margin: 1, width: 240, errorCorrectionLevel: 'L', color: { dark: '#000000', light: '#ffffff' } });
      state = null;
      stop();
      timer = setInterval(poll, POLL_MS);
    } catch (e) {
      error = $t('linkguest.failed', { text: errText(e) });
    } finally {
      busy = false;
    }
  }

  async function decide(yes) {
    error = '';
    try {
      await App.LinkGuestMatched(yes);
      if (yes) matched = true;
      else { stop(); invitation = qr = ''; matched = false; state = null; }
    } catch (e) {
      fail(e);
    }
  }

  async function copy() {
    try { await navigator.clipboard.writeText(invitation); copied = true; setTimeout(() => (copied = false), 2000); } catch (_) { /* the text is selectable below */ }
  }

  async function cancel() {
    stop();
    try { await App.LinkGuestCancel(); } catch (_) { /* already gone */ }
    invitation = qr = '';
    state = null;
    matched = false;
  }

  async function enter() {
    busy = true;
    try { await enterLinked(); } catch (e) { error = $t('linkguest.failed', { text: errText(e) }); } finally { busy = false; }
  }
</script>

<div class="stack">
  <div>
    <h2>{$t('linkguest.title')}</h2>
    <p class="muted small lead">{$t('linkguest.hint')}</p>
    <p class="small error">{$t('linkguest.warn')}</p>
  </div>

  {#if step === 'ask'}
    <form class="stack" on:submit|preventDefault={start}>
      <Input type="password" label={$t('auth.newPassword')} bind:value={password} />
      <Input type="password" label={$t('auth.repeatPassword')} bind:value={confirm} />
      <Select label={$t('linkguest.country')} bind:value={country} options={countries} />
      <Button variant="primary" size="lg" block type="submit" loading={busy} disabled={!linkPasswordOk(password, confirm) || !linkCountryOk(country)}>{busy ? $t('linkguest.starting') : $t('linkguest.start')}</Button>
    </form>
  {:else if step === 'wait'}
    <p class="small muted">{$t('linkguest.scan')}</p>
    {#if qr}<img class="qr" src={qr} alt="" width="240" height="240" />{/if}
    <textarea class="mono small" rows="3" readonly value={invitation} aria-label={$t('linkguest.copy')}></textarea>
    <div class="row">
      <Button size="sm" on:click={copy}>{copied ? $t('linkguest.copied') : $t('linkguest.copy')}</Button>
      <span class="grow"></span>
      <Button variant="ghost" size="sm" on:click={cancel}>{$t('linkguest.cancel')}</Button>
    </div>
    <p class="small faint">{$t('linkguest.waiting')}</p>
  {:else if step === 'code'}
    {#if !matched}
      <p>{$t('linkguest.compare')}</p>
      <p class="code"><strong>{codeText(state.code)}</strong></p>
      <div class="row">
        <Button variant="primary" on:click={() => decide(true)}>{$t('linkguest.match')}</Button>
        <Button on:click={() => decide(false)}>{$t('linkguest.noMatch')}</Button>
      </div>
    {:else}
      <p class="code"><strong>{codeText(state.code)}</strong></p>
      <p class="small faint">{$t('linkguest.afterMatch')}</p>
    {/if}
  {:else}
    <p class="ok">{$t('linkguest.done')}</p>
    {#if !state.copy}<p class="small muted">{$t('linkguest.noCopy')}</p>{/if}
    <p class="small muted">{$t('linkguest.noPhrase')}</p>
    <Button variant="primary" size="lg" block loading={busy} on:click={enter}>{$t('linkguest.go')}</Button>
  {/if}

  {#if error}
    <p class="small error">{error}</p>
    {#if !invitation}<Button size="sm" on:click={() => (error = '')}>{$t('linkguest.retry')}</Button>{/if}
  {/if}
</div>

<style>
  .code { font-size: 2rem; letter-spacing: 0.12em; }
  .qr { align-self: center; background: #fff; border-radius: var(--r-md); }
  textarea { width: 100%; resize: none; }
</style>
