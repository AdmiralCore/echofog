<script>
  /** Find somebody by name (names.md sections 5, 8 and 9). A request goes out when the person confirms it. */
  import { createEventDispatcher, onMount } from 'svelte';
  import { App, errText } from '../api.js';
  import { t, intlLocale } from '../i18n/index.js';
  import { ask } from '../stores/dialog.js';
  import { names, refreshNames } from '../stores/names.js';
  import { searchQuery, retryLater, MAX_FOUND } from '../names.js';

  const dispatch = createEventDispatcher();

  let input = '';
  let busy = false;
  let note = null; // { key, params }
  let warning = null; // { name, verified }
  let found = [];
  let more = false;

  onMount(refreshNames);

  const when = (s) => (s ? new Date(s * 1000).toLocaleTimeString(intlLocale(), { hour: '2-digit', minute: '2-digit' }) : $t('names.search.later'));
  const busyNote = (a) => ({ key: a.status === 'no-relay' ? 'names.err.no-relay' : 'names.search.busy', params: { date: when(a.retryAt) } });

  async function find() {
    const q = searchQuery(input);
    found = [];
    more = false;
    warning = null;
    note = q.kind === 'short' || q.kind === 'bad' ? { key: 'names.search.' + q.kind } : null;
    if (note) return;
    if (q.kind === 'exact') return add(q.text, false);
    busy = true;
    try {
      const a = await App.NamesSearch(q.text);
      if (retryLater(a.status) || a.status === 'no-relay') note = busyNote(a);
      else {
        found = (a.names || []).slice(0, MAX_FOUND);
        more = !!a.more;
        if (!found.length) note = { key: 'names.search.none' };
      }
    } catch (err) {
      note = { key: '', text: errText(err) };
    } finally {
      busy = false;
    }
  }

  async function add(name, consent) {
    busy = true;
    note = null;
    try {
      const a = await App.NamesAdd(name, consent);
      if (a.status === 'entry-needs-consent') {
        busy = false;
        const yes = await ask({ title: $t('names.consent.title'), message: $t('names.consent.body', { name }), confirm: $t('names.consent.yes') });
        if (yes && !consent) await add(name, true);
        return;
      }
      if (a.moved) warning = { name, verified: !!a.movedVerified };
      if (a.status === 'ok') {
        note = { key: 'names.search.added', params: { name } };
        dispatch('added', a.peerId);
      } else if (retryLater(a.status) || a.status === 'no-relay') note = busyNote(a);
      else note = { key: 'names.search.none' };
    } catch (err) {
      note = { key: '', text: errText(err) };
    } finally {
      busy = false;
    }
  }
</script>

{#if $names.available}
  <form class="stack tight" on:submit|preventDefault={find}>
    <div class="eyebrow">{$t('names.search.title')}</div>
    <div class="row">
      <input class="grow" bind:value={input} placeholder={$t('names.search.input')} maxlength="33" autocomplete="off" spellcheck="false" />
      <button type="submit" disabled={busy || !input.trim()}>{$t('names.search.find')}</button>
    </div>
    {#if warning}
      <p class="small error" role="alert">{$t('names.search.moved', { name: warning.name })}{#if warning.verified}. {$t('names.search.movedVerified')}{/if}</p>
    {/if}
    {#each found as name (name)}
      <div class="row"><span class="grow">@{name}</span><button type="button" class="ghost small" disabled={busy} on:click={() => add(name, false)}>{$t('names.search.add')}</button></div>
    {/each}
    {#if more}<p class="small faint">{$t('names.search.more')}</p>{/if}
    {#if note}<p class="small muted" role="status">{note.key ? $t(note.key, note.params) : note.text}</p>{/if}
  </form>
{/if}
