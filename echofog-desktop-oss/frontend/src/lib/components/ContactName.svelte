<script>
  /** The name of a contact in their card (names.md section 8): the mark, the check, the weekly checks. The mark of a
   *  confirmed name is not the mark of a compared safety code. */
  import { App, errText } from '../api.js';
  import { t, lang, intlLocale } from '../i18n/index.js';
  import { names, refreshNames } from '../stores/names.js';
  import { markLine } from '../names.js';

  export let peerId;

  let c = null;
  let busy = false;
  let note = '';
  let asked = '';

  async function load(id) {
    c = null;
    note = '';
    if (!id) return;
    await refreshNames();
    try {
      const got = await App.NamesOfContact(id);
      if (id === peerId) c = got;
    } catch (_) {
      /* a core without names */
    }
  }
  $: if (peerId !== asked) load((asked = peerId));
  $: line = markLine(c);
  $: date = $lang && ((s) => new Date(s * 1000).toLocaleDateString(intlLocale()));

  async function check() {
    busy = true;
    note = '';
    try {
      const got = await App.NamesCheckContact(peerId);
      // a check that could not be made changes nothing of what is shown
      if (got.status === 'ok') c = got;
      else note = $t('names.card.noAnswer');
    } catch (err) {
      note = errText(err);
    } finally {
      busy = false;
    }
  }

  async function weekly(e) {
    try {
      await App.NamesSetWeekly(e.currentTarget.checked);
    } catch (err) {
      note = errText(err);
    }
    await refreshNames(); // the box shows what the core holds
  }
</script>

{#if $names.available && c?.name}
  <div class="stack tight contact-name">
    <p class="small"><b>@{c.name}</b></p>
    {#if line}
      <p class="small" class:error={c.moved} class:muted={!c.moved} role={c.moved ? 'alert' : undefined}>{#if c.moved}<b>{$t('names.movedTitle')}.</b> {/if}{$t(line.key, { name: line.name, date: line.at ? date(line.at) : '' })}</p>
      <p class="small faint">{$t(c.moved ? 'names.movedKept' : 'names.card.confirmedHint')}</p>
    {/if}
    <button class="small" disabled={busy} on:click={check}>{$t('names.card.check')}</button>
    {#if note}<p class="small faint" role="status">{note}</p>{/if}
    <label class="row small"><input type="checkbox" checked={$names.weekly} on:change={weekly} /> <span>{$t('names.card.weekly')}</span></label>
    <p class="small faint">{$t('names.weeklyHint')}</p>
  </div>
{/if}

<style>
  .contact-name { padding: 0 var(--space-4, 16px) var(--space-3, 12px); }
</style>
