<script>
  /** The user's own name (names.md sections 3, 7 and 9): claim, find me by it, change, release. */
  import { onMount } from 'svelte';
  import { App, errText } from '../api.js';
  import { t, lang, intlLocale } from '../i18n/index.js';
  import { ask } from '../stores/dialog.js';
  import { names, refreshNames } from '../stores/names.js';
  import { checkName, canRegister, claimOutcome } from '../names.js';
  import Icon from './ui/Icon.svelte';

  let input = '';
  let findable = null; // no preselection: the person says it
  let renaming = false;
  let busy = false;
  let error = '';
  let outcome = null; // { key, retryAt }
  let done = ''; // the name just registered

  onMount(refreshNames);

  $: n = $names;
  $: check = checkName(input);
  $: form = n.available && (renaming || (!n.name && !n.pending));
  $: date = $lang && ((s) => (s ? new Date(s * 1000).toLocaleDateString(intlLocale()) : ''));
  $: time = $lang && ((s) => (s ? new Date(s * 1000).toLocaleTimeString(intlLocale(), { hour: '2-digit', minute: '2-digit' }) : $t('names.search.later')));

  async function act(call) {
    busy = true;
    error = '';
    outcome = null;
    done = '';
    try {
      const answer = await call();
      const o = claimOutcome(answer);
      if (o.key) outcome = { ...o, retryAt: answer.retryAt };
      await refreshNames();
      return answer?.status === 'ok' || o.waits;
    } catch (err) {
      error = errText(err);
      return false;
    } finally {
      busy = false;
    }
  }

  async function register() {
    if (!canRegister(input, findable)) return;
    const name = check.name;
    if (await act(() => App.NamesClaim(name, findable))) {
      if (!outcome) done = name;
      input = '';
      renaming = false;
    }
  }

  async function flip(e) {
    const box = e.currentTarget;
    await act(() => App.NamesSetFindable(box.checked));
    box.checked = !!$names.findable; // a refused change is not left ticked
  }

  async function weekly(e) {
    error = '';
    try {
      await App.NamesSetWeekly(e.currentTarget.checked);
    } catch (err) {
      error = errText(err);
    }
    await refreshNames(); // the box shows what the core holds
  }

  function startRename() {
    findable = !!n.findable;
    renaming = true;
    outcome = null;
  }

  async function release() {
    if (!(await ask({ title: $t('names.release'), message: $t('names.releaseAsk', { name: n.name }), confirm: $t('names.releaseYes'), danger: true }))) return;
    await act(() => App.NamesRelease());
  }
</script>

{#if n.available}
  <section class="card stack">
    <div class="card-head">
      <span class="ico"><Icon name="users" size={16} /></span>
      <div class="grow">
        <h2>{$t('names.title')}</h2>
        <p class="small muted">{$t('names.hint')}</p>
      </div>
    </div>

    {#if n.name && !renaming}
      <p><b>{$t('names.mine', { name: n.name })}</b></p>
      {#if n.renewed}<p class="small faint">{$t('names.renewed', { date: date(n.renewed) })}</p>{/if}
      <label class="row"><input type="checkbox" checked={n.findable} disabled={busy} on:change={flip} /> <span>{$t('names.findable')}</span></label>
      <p class="small faint">{$t('names.findableHint')}</p>
      <p class="small faint">{$t('names.told')}</p>
      {#if n.renameFrom * 1000 > Date.now()}<p class="small faint">{$t('names.renameFrom', { date: date(n.renameFrom) })}</p>{/if}
      <div class="row">
        <button disabled={busy || n.renameFrom * 1000 > Date.now()} on:click={startRename}>{$t('names.rename')}</button>
        <button class="ghost" disabled={busy} on:click={release}>{$t('names.release')}</button>
      </div>
    {/if}

    {#if n.pending}
      <p class="small">@{n.pending.name}: {$t('names.pending')}</p>
      <p class="small muted">{$t(claimOutcome(n.pending).key || 'names.err.unavailable', { date: date(n.pending.retryAt), time: time(n.pending.retryAt) })}</p>
    {/if}

    {#if form}
      <form class="stack tight" on:submit|preventDefault={register}>
        <div class="row"><span class="faint">@</span><input class="grow" bind:value={input} placeholder={$t('names.input')} maxlength="33" autocomplete="off" spellcheck="false" aria-label={$t('names.input')} /></div>
        <p class="small" class:faint={!input || !check.error} class:error={input && check.error}>{input && check.error ? $t('names.check.' + check.error) : $t('names.rules')}</p>
        <fieldset class="stack tight">
          <legend class="small">{$t('names.findable')}</legend>
          <label class="row"><input type="radio" bind:group={findable} value={true} /> <span>{$t('names.choiceYes')}</span></label>
          <label class="row"><input type="radio" bind:group={findable} value={false} /> <span>{$t('names.hidden')}</span></label>
        </fieldset>
        <p class="small faint">{$t('names.told')}</p>
        <div class="row">
          <button class="primary" type="submit" disabled={busy || !canRegister(input, findable)}>{$t('names.register')}</button>
          {#if renaming}<button type="button" on:click={() => (renaming = false)}>{$t('common.cancel')}</button>{/if}
        </div>
      </form>
    {/if}

    {#if busy}<div class="stack tight" role="status"><progress></progress><p class="small muted">{$t('names.working')}</p></div>{/if}
    {#if outcome && !n.pending}<p class="small" class:error={!outcome.waits} role="status">{$t(outcome.key, { date: date(outcome.retryAt), time: time(outcome.retryAt) })}</p>{/if}
    {#if done && !outcome}<p class="small" role="status">{$t('names.done', { name: done })}</p>{/if}
    {#if error}<p class="small error">{error}</p>{/if}

    <label class="row"><input type="checkbox" checked={n.weekly} disabled={busy} on:change={weekly} /> <span>{$t('names.card.weekly')}</span></label>
    <p class="small faint">{$t('names.weeklyHint')}</p>
  </section>
{/if}

<style>
  fieldset { border: 0; padding: 0; margin: 0; }
  input[type='radio'] { width: auto; flex: none; margin: 0; }
  progress { width: 100%; }
</style>
