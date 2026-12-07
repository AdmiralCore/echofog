<script>
  /** Find somebody by name (names.md sections 5, 8 and 9). A request goes out when the person confirms it. */
  import { createEventDispatcher, onMount } from 'svelte';
  import { App, errText } from '../api.js';
  import { t, intlLocale } from '../i18n/index.js';
  import { ask } from '../stores/dialog.js';
  import { names, refreshNames } from '../stores/names.js';
  import { searchQuery, searchNote, MAX_FOUND } from '../names.js';

  const dispatch = createEventDispatcher();

  let input = '';
  let busy = false;
  let note = null; // { key, params }
  let warning = null; // { name, verified }
  let found = [];
  let more = false;

  onMount(refreshNames);

  const clock = (s) => new Date(s * 1000).toLocaleTimeString(intlLocale(), { hour: '2-digit', minute: '2-digit' });
  const when = (s) => (s ? $t('names.search.after', { time: clock(s) }) : $t('names.search.later'));
  const noteFor = (a) => ({ key: searchNote(a.status), params: { time: when(a.retryAt) } });

  async function find() {
    const q = searchQuery(input);
    found = [];
    more = false;
    warning = null;
    note = q.kind === 'short' || q.kind === 'bad' ? { key: 'names.search.' + q.kind } : null;
    if (note) return;
    if (q.kind === 'exact') return add(q.text, false, false);
    busy = true;
    try {
      const a = await App.NamesSearch(q.text);
      if (a.status !== 'ok') note = noteFor(a);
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

  // consent: the person allowed a node named in the link; newKey: they chose to add a key that is not the one the
  // name led to before. Each is asked for on its own, and nothing is added before the answer.
  async function add(name, consent, newKey) {
    busy = true;
    note = null;
    try {
      const a = await App.NamesAdd(name, consent, newKey);
      if (a.status === 'key-changed') {
        warning = { name, verified: !!a.movedVerified };
        busy = false;
        const message = [$t('names.search.moved', { name }) + '.', $t('names.movedKept'), a.movedVerified ? $t('names.movedVerified') : ''].filter(Boolean).join(' ');
        const yes = await ask({ title: $t('names.movedTitle'), message, confirm: $t('names.movedAdd'), danger: true });
        if (yes && !newKey) await add(name, consent, true);
        return;
      }
      if (a.status === 'entry-needs-consent') {
        busy = false;
        const yes = await ask({ title: $t('names.consent.title'), message: $t('names.consent.body'), confirm: $t('names.consent.yes') });
        if (yes && !consent) await add(name, true, newKey);
        return;
      }
      if (a.status === 'ok') {
        note = { key: 'names.search.added', params: { name } };
        dispatch('added', a.peerId);
      } else note = noteFor(a);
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
      <p class="small error" role="alert"><b>{$t('names.movedTitle')}.</b> {$t('names.search.moved', { name: warning.name })}. {$t('names.movedKept')}{#if warning.verified}{' '}{$t('names.movedVerified')}{/if}</p>
    {/if}
    {#if found.length}
      <div class="stack tight found">
        {#each found as name (name)}
          <div class="row"><span class="grow">@{name}</span><button type="button" class="ghost small" disabled={busy} on:click={() => add(name, false, false)}>{$t('names.search.add')}</button></div>
        {/each}
      </div>
    {/if}
    {#if more}<p class="small faint">{$t('names.search.more')}</p>{/if}
    {#if busy}<p class="small muted" role="status">{$t('names.search.searching')}</p>{/if}
    {#if note}<p class="small muted" role="status">{note.key ? $t(note.key, note.params) : note.text}</p>{/if}
  </form>
{/if}

<style>
  /* 20 names must not push the list of chats off the screen */
  .found { max-height: 30vh; overflow-y: auto; flex-shrink: 0; }
</style>
