<script>
  // The copy of the account (ACCOUNT-EXPORT-1): save one under a password, or restore from one on a new profile
  // that was made with the same recovery phrase.
  import { App, errText } from '../api.js';
  import { t } from '../i18n/index.js';
  import { MIN_COPY_PASSWORD, copyPasswordOk, copyProblem, copySummary } from '../accountcopy.js';
  import Icon from './ui/Icon.svelte';

  let password = '';
  let busy = false;
  let error = '';
  let notice = '';

  const problemText = (e) => {
    const p = copyProblem(e);
    return p === 'other' ? $t('accountcopy.other') : p === 'wrong' ? $t('accountcopy.wrong') : $t('accountcopy.failed', { text: errText(e) });
  };

  async function save() {
    error = notice = '';
    if (!copyPasswordOk(password)) return (error = $t('accountcopy.short'));
    busy = true;
    try {
      const path = await App.AccountCopySave(password);
      if (path) notice = $t('accountcopy.saved', { path });
    } catch (e) {
      error = problemText(e);
    } finally {
      busy = false;
    }
  }

  async function restore() {
    error = notice = '';
    if (!password) return (error = $t('accountcopy.short'));
    busy = true;
    try {
      const path = await App.AccountCopyPick();
      if (!path) return;
      const s = copySummary(await App.AccountCopyOpen(path, password));
      notice = $t('accountcopy.restored', s) + (s.profile ? ' ' + $t('accountcopy.restoredProfile') : '');
    } catch (e) {
      error = problemText(e);
    } finally {
      busy = false;
    }
  }
</script>

<div class="card stack">
  <div class="card-head">
    <span class="ico"><Icon name="download" size={19} /></span>
    <div class="grow">
      <h2>{$t('accountcopy.title')}</h2>
      <p class="small muted">{$t('accountcopy.hint')}</p>
    </div>
  </div>
  <input type="password" bind:value={password} placeholder={$t('accountcopy.password')} aria-label={$t('accountcopy.password')} autocomplete="off" disabled={busy} />
  <p class="small faint">{$t('accountcopy.passwordHint', { n: MIN_COPY_PASSWORD })}</p>
  <div class="row">
    <button class="primary" on:click={save} disabled={busy || !password}>{$t('accountcopy.save')}</button>
    <button on:click={restore} disabled={busy || !password}>{$t('accountcopy.restore')}</button>
  </div>
  {#if error}<p class="small error">{error}</p>{/if}
  {#if notice}<p class="small ok">{notice}</p>{/if}
</div>
