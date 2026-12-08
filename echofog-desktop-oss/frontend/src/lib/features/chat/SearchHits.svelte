<script>
  import { onDestroy } from 'svelte';
  import { t, lang } from '../../i18n/index.js';
  import { when } from '../../format.js';
  import { chats, openChat, openChannel } from '../../stores/chats.js';
  import { jumpTo } from '../../stores/saved.js';
  import { searchChats } from '../../stores/search.js';
  import { searchWanted, hitTarget, snippetParts } from '../../searchhit.js';
  import Icon from '../../components/ui/Icon.svelte';

  /** Messages that hold the words of the chat list's search, from every chat (CHAT-SEARCH-1): tab "Messages". */
  export let query = '';

  let hits = [];
  let next = '';
  let busy = false;
  let failed = false;
  let timer;
  let seq = 0;

  $: schedule(query);
  function schedule(q) {
    clearTimeout(timer);
    seq++;
    hits = [];
    next = '';
    failed = false;
    if (!searchWanted(q)) { busy = false; return; }
    busy = true;
    timer = setTimeout(() => load(''), 250);
  }
  async function load(cursor) {
    const mine = seq;
    busy = true;
    try {
      const page = await searchChats(null, query, cursor, 20);
      if (mine !== seq) return;
      hits = cursor ? [...hits, ...page.hits] : page.hits;
      next = page.next;
    } catch (_) {
      if (mine === seq) failed = true;
    } finally {
      if (mine === seq) busy = false;
    }
  }
  onDestroy(() => { clearTimeout(timer); seq++; });

  const nameOf = (list, id) => (list.find((c) => c.id === id) || {}).name || '';

  async function open(hit) {
    const { chatId, channel } = hitTarget(hit);
    await openChat(chatId);
    if (channel) await openChannel(channel);
    jumpTo.set({ chatId, msgId: hit.msg.id });
  }
</script>

{#if searchWanted(query)}
  <div class="section">{$t('chats.searchMessages')}{#if hits.length}<span class="cnt">{hits.length}{next ? '+' : ''}</span>{/if}</div>
  {#each hits as h (h.ref.kind + h.ref.id + (h.ref.channel || '') + h.msg.id)}
    <button class="hit" on:click={() => open(h)}>
      <span class="row">
        <span class="grow who">{nameOf($chats, hitTarget(h).chatId)}</span>
        <span class="time">{when(h.msg.ts, $lang)}</span>
      </span>
      <span class="snip">{#each snippetParts(h.snippet, h.marks) as p}{#if p.hit}<mark>{p.text}</mark>{:else}{p.text}{/if}{/each}</span>
    </button>
  {/each}
  {#if busy}
    <p class="small muted note">{$t('chats.searching')}</p>
  {:else if failed}
    <p class="small muted note">{$t('chats.searchFailed')}</p>
  {:else if !hits.length}
    <p class="small muted note">{$t('chats.searchNoMessages')}</p>
  {:else if next}
    <button class="more small" on:click={() => load(next)}><Icon name="chevronDown" size={14} /> {$t('chats.searchMore')}</button>
  {/if}
{/if}

<style>
  .section { display: flex; align-items: center; gap: 6px; padding: 12px 10px 4px; font-size: var(--fs-2xs); font-weight: var(--fw-bold); color: var(--faint); letter-spacing: 0.05em; text-transform: uppercase; }
  .section .cnt { font-weight: var(--fw-medium); letter-spacing: 0; }
  .hit { display: flex; flex-direction: column; gap: 2px; width: 100%; text-align: left; padding: 8px 10px; border-radius: var(--r-md); background: transparent; border: none; }
  .hit:hover { background: var(--surface-2); }
  .row { display: flex; align-items: baseline; gap: 8px; }
  .who { font-weight: var(--fw-semibold); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .time { font-size: var(--fs-2xs); color: var(--faint); flex: none; }
  .snip { color: var(--muted); font-size: var(--fs-sm); overflow: hidden; display: -webkit-box; -webkit-line-clamp: 2; line-clamp: 2; -webkit-box-orient: vertical; word-break: break-word; }
  mark { background: var(--accent-soft); color: var(--accent-fg); border-radius: 3px; padding: 0 1px; }
  .note { padding: 8px 12px; }
  .more { display: flex; align-items: center; gap: 6px; margin: 4px auto 8px; }
</style>
