<script>
  /** Removal of a profile whose key file is damaged: no password opens it, so its name is typed. */
  import { createEventDispatcher } from 'svelte';
  import { removeDamagedProfile, errText } from '../stores/session.js';
  import { t } from '../i18n/index.js';
  import Button from './ui/Button.svelte';
  import Input from './ui/Input.svelte';

  export let name;
  export let cancellable = false;

  const dispatch = createEventDispatcher();
  let typed = '';
  let busy = false;
  let error = '';

  async function remove() {
    if (typed !== name) return;
    busy = true;
    error = '';
    try {
      await removeDamagedProfile(name, typed);
      dispatch('removed');
    } catch (err) {
      error = errText(err);
    } finally {
      busy = false;
    }
  }
</script>

<form class="damaged" on:submit|preventDefault={remove}>
  <p class="small error" role="alert">{$t('auth.keyDamaged')}</p>
  <p class="small muted">{$t('auth.confirmDelete', { name })}</p>
  <Input label={$t('auth.typeName', { name })} bind:value={typed} autocomplete="off" spellcheck="false" />
  {#if error}<p class="small error" role="alert">{error}</p>{/if}
  <div class="row">
    {#if cancellable}<Button className="grow" on:click={() => dispatch('cancel')} disabled={busy}>{$t('common.cancel')}</Button>{/if}
    <Button className="grow" variant="danger-solid" type="submit" disabled={busy || typed !== name}>{$t('auth.delete')}</Button>
  </div>
</form>

<style>
  .damaged { display: flex; flex-direction: column; gap: var(--sp-3); padding: var(--sp-3); border-radius: var(--r-md); background: var(--surface-2); border: 1px solid var(--border); }
</style>
