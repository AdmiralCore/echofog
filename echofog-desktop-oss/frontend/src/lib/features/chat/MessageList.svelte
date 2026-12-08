<script>
  import { afterUpdate, onDestroy, onMount, tick } from 'svelte';
  import { messages, hasOlder, loadOlder, markRead } from '../../stores/chats.js';
  import { jumpTo } from '../../stores/saved.js';
  import { time } from '../../format.js';
  import { t, lang, intlLocale } from '../../i18n/index.js';
  import Avatar from '../../components/ui/Avatar.svelte';
  import { feedPref, feedMode } from '../../stores/feed.js';
  import Icon from '../../components/ui/Icon.svelte';
  import { reduced, pop, enterPlan, deletedNow, planFlip, unseenBelow, cssToken, DUR } from '../../motion.js';
  import MessageBubble from './MessageBubble.svelte';
  import { collapse } from '../../album.js';
  import { withMissed } from '../../missed.js';
  import { withNotices } from '../../localnotices.js';
  import { App, on } from '../../api.js';
  import { withFiles } from '../../dmfiles.js';
  import { transfers } from '../../stores/files.js';
  import { missedBook } from '../../stores/missed.js';
  import { sameGroup, dayKey } from './context.js';

  /** The main history: days, message groups, scrolling, older pages, and the read point. */
  export let conv;
  export let q = ''; // the search
  export let matches = []; // ids that match it
  export let currentMatch = '';
  export let broadcast = false; // a broadcast channel: a feed of posts, each one on its own

  let scroller;
  // an album is drawn as one message (docs/protocol/v2/album.md)
  $: feed = collapse($messages);
  // the missed calls stand among the messages; those older than the loaded page wait for it
  // the files of a direct chat are cards of their own: the core keeps them as transfers, not as messages
  // the service lines of this device alone; read when the chat is opened and when the core says one was added
  let local = [];
  let localOf = '';
  async function readLocal(peer) {
    localOf = peer;
    if (!peer) { local = []; return; }
    try {
      const got = await App.ChatLocalNotices({ kind: 'dm', id: peer });
      if (localOf === peer) local = Array.isArray(got) ? got : [];
    } catch (_) { local = []; /* an older core has none */ }
  }
  $: peer = conv.kind === 'direct' ? conv.peerId : '';
  $: if (peer !== localOf) readLocal(peer);
  onDestroy(on('app:notice', (n) => { if (n?.kind === 'local-line') readLocal(localOf); }));
  $: rows = conv.kind === 'direct'
    ? withNotices(withMissed(withFiles(feed.list, $transfers, conv.peerId), $missedBook, conv.peerId, $t('chats.missedLine')).filter((m, i, all) => !$hasOlder || !m.id.startsWith('missed:') || all.slice(0, i).some((x) => !x.id.startsWith('missed:'))), local, $t, conv.name, $hasOlder)
    : feed.list;

  // ---- scrolling ---------------------------------------------------------------------------------
  // The end of the chat stays in view while I am there; scrolling to the top loads older messages
  // without moving what is on screen.
  let newestId = '';
  let atBottom = true;
  let prepending = null; // { height, top, firstId } before an older page is put in front
  let shownId = '';
  $: if (conv.id !== shownId) {
    shownId = conv.id;
    newestId = '';
    lastRead = '';
    atBottom = true;
    known = null;
    openedAt = Date.now();
    seenDeleted = new Map();
    unseen = 0;
    plan = new Map();
  }

  // ---- motion (MOTION-1a) ---------------------------------------------------------------------------
  // Only a message that appeared just now, and only a few at a time, moves: the first page of a chat, an older
  // page, a batch after a reconnect and a window nobody looks at are drawn at once (motion.js: enterPlan).
  let known = null; // the ids the feed showed; null until the chat has shown its first page
  let openedAt = Date.now();
  let plan = new Map(); // id -> { kind, delay } for the messages that move as they come in
  let seenDeleted = new Map(); // id -> deleted, to find a message that has just been deleted
  let collapsing = new Set();
  let unseen = 0; // new messages of others while the end is out of view
  let away = false; // the end is far: the button "down" shows
  let flipBefore = null; // where the rows were before a deletion

  function rectsNow() {
    const map = new Map();
    if (!scroller) return map;
    for (const el of scroller.querySelectorAll('[data-mid]')) {
      const r = el.getBoundingClientRect();
      map.set(el.getAttribute('data-mid'), { left: r.left, top: r.top, right: r.right, bottom: r.bottom });
    }
    return map;
  }

  function track(list) {
    const visible = typeof document === 'undefined' || document.visibilityState !== 'hidden';
    // the first page may arrive a moment after the chat opens: that is history, not news
    let k = known;
    if (k && k.size === 0 && list.length && Date.now() - openedAt < 1200) k = null;
    const added = k ? list.filter((m) => !k.has(m.id)) : [];
    plan = enterPlan({ known: k, msgs: list, prepending: !!prepending, visible });
    unseen = unseenBelow({ atBottom, added: prepending ? [] : added, current: unseen });
    known = new Set(list.map((m) => m.id));
    const gone = deletedNow(seenDeleted, list);
    seenDeleted = new Map(list.map((m) => [m.id, !!m.deleted]));
    if (gone.length && visible && !$reduced) {
      flipBefore = rectsNow(); // the layout is still the old one: the neighbours slide from here
      collapsing = new Set(gone);
      setTimeout(() => { collapsing = new Set(); }, DUR('--dur-fast'));
    }
  }
  $: track($messages);

  function slideNeighbours() {
    if (!flipBefore || !scroller) return;
    const before = flipBefore;
    flipBefore = null;
    const after = rectsNow();
    const ease = cssToken('--ease-inout', 'ease-in-out');
    const duration = DUR('--dur');
    for (const { id, dx, dy } of planFlip(before, after, scroller.getBoundingClientRect())) {
      const el = scroller.querySelector(`[data-mid="${CSS.escape(id)}"]`);
      if (el && el.animate) el.animate([{ transform: `translate(${dx}px, ${dy}px)` }, { transform: 'none' }], { duration, easing: ease });
    }
  }

  function toEnd() {
    if (!scroller) return;
    scroller.scrollTo({ top: scroller.scrollHeight, behavior: $reduced ? 'auto' : 'smooth' });
    unseen = 0;
  }

  afterUpdate(() => {
    slideNeighbours();
    if (pendingJump && $messages.some((m) => m.id === pendingJump)) {
      const id = pendingJump;
      pendingJump = '';
      newestId = $messages[$messages.length - 1].id;
      reveal(id);
      return;
    }
    if (!scroller) return;
    if (prepending && $messages.length && $messages[0].id !== prepending.firstId) {
      scroller.scrollTop = scroller.scrollHeight - prepending.height + prepending.top;
      prepending = null;
      return;
    }
    const last = $messages[$messages.length - 1];
    const id = last ? last.id : '';
    if (id !== newestId) {
      // opening a chat jumps straight to the end; a new message glides into view
      const first = !newestId;
      newestId = id;
      if (first || atBottom || (last && last.mine)) {
        scroller.scrollTo({ top: scroller.scrollHeight, behavior: first || $reduced ? 'auto' : 'smooth' });
        atBottom = true;
        readSoon();
      }
    }
    // a first page that does not fill the window: fetch more until it does
    if (!prepending && $hasOlder && scroller.scrollHeight <= scroller.clientHeight + 40) older();
  });

  function onScroll() {
    const rest = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight;
    atBottom = rest < 80;
    away = rest > 240;
    if (atBottom) unseen = 0;
    if (scroller.scrollTop < 160 && $hasOlder && !prepending) older();
    if (atBottom) readSoon();
  }

  async function older() {
    prepending = { height: scroller.scrollHeight, top: scroller.scrollTop, firstId: $messages[0]?.id || '' };
    if (!(await loadOlder())) prepending = null;
  }

  // ---- read -------------------------------------------------------------------------------------
  // The chat counts as read up to its newest message once that is on screen in a window in front.
  let lastRead = '';
  let readTimer;
  function readSoon() {
    clearTimeout(readTimer);
    readTimer = setTimeout(() => {
      const last = $messages[$messages.length - 1];
      if (!last || !atBottom || !document.hasFocus()) return;
      if (last.id === lastRead && !conv.unread) return;
      lastRead = last.id;
      markRead(last.id);
    }, 1000);
  }

  /** Scrolls a message into view; flash marks it for a moment. */
  let flashId = '';
  export async function reveal(target, flash = true) {
    await tick();
    const id = feed.shownAs[target] || target;
    const el = scroller?.querySelector(`[data-mid="${CSS.escape(id)}"]`);
    if (!el) return;
    el.scrollIntoView({ block: 'center', behavior: $reduced ? 'auto' : 'smooth' });
    if (flash) {
      flashId = id;
      // two soft pulses (chat.css: three times the hero time)
      setTimeout(() => { if (flashId === id) flashId = ''; }, DUR('--dur-hero') * 3 + 60);
    }
  }

  /** Scrolls to a message, loading older pages until it is there (a pin or a quote far back). */
  export async function goTo(id) {
    for (let i = 0; i < 40 && !$messages.some((m) => m.id === id); i++) {
      if (!$hasOlder) break;
      prepending = { height: scroller.scrollHeight, top: scroller.scrollTop, firstId: $messages[0]?.id || '' };
      if (!(await loadOlder())) { prepending = null; break; }
      await tick();
    }
    reveal(id);
  }

  // a saved message opened from the saved list: scroll to it once it is loaded
  let pendingJump = '';
  const unJump = jumpTo.subscribe((j) => {
    if (!j || j.chatId !== conv.id) return;
    jumpTo.set(null);
    if ($messages.some((m) => m.id === j.msgId)) reveal(j.msgId);
    else { pendingJump = j.msgId; goTo(j.msgId); } // far back: the pages before it are loaded first
  });

  // the area shrinks when a bar appears above it (pins) or the composer grows: stay at the end
  const ro = new ResizeObserver(() => {
    if (atBottom && scroller) scroller.scrollTop = scroller.scrollHeight;
  });
  onMount(() => { if (scroller) ro.observe(scroller); });
  onDestroy(() => {
    ro.disconnect();
    clearTimeout(readTimer);
    unJump();
  });

  function dayLabel(ts) {
    const d = new Date(ts || 0);
    const today = new Date();
    if (d.toDateString() === today.toDateString()) return $t('chats.today');
    if (d.toDateString() === new Date(Date.now() - 864e5).toDateString()) return $t('chats.yesterday');
    return d.toLocaleDateString(intlLocale(), { day: 'numeric', month: 'long', ...(d.getFullYear() === today.getFullYear() ? {} : { year: 'numeric' }) });
  }
</script>

<div class="messages" data-feed={feedMode($feedPref, conv.kind === 'group' ? conv.members || 0 : 0)} data-broadcast={broadcast ? '' : undefined} bind:this={scroller} on:scroll={onScroll}>
  {#if $hasOlder}<div class="older small faint">{$t('chats.loadingOlder')}</div>{/if}
  {#each rows as m, i (m.id)}
    {#if i === 0 || dayKey(rows[i - 1].ts) !== dayKey(m.ts)}
      <div class="day"><span>{dayLabel(m.ts, $lang)}</span></div>
    {/if}
    {#if m.system}
      <div class="system small" data-mid={m.id}>{m.text} · {time(m.ts, $lang)}</div>
    {:else}
      <MessageBubble {m} {conv} {q}
        first={broadcast || !sameGroup(rows[i - 1], m) || dayKey(rows[i - 1].ts) !== dayKey(m.ts)}
        last={broadcast || !sameGroup(m, rows[i + 1]) || dayKey(rows[i + 1].ts) !== dayKey(m.ts)}
        hit={!!q && matches.some((id) => (feed.shownAs[id] || id) === m.id)} current={m.id === (feed.shownAs[currentMatch] || currentMatch)} flash={m.id === flashId}
        enter={plan.get(m.id) || null} collapsing={collapsing.has(m.id)} />
    {/if}
  {:else}
    <div class="empty">
      <Avatar id={conv.peerId || conv.id} name={conv.name} size={64} />
      <p class="small muted">{$t('chats.sayHi', { name: conv.name })}</p>
    </div>
  {/each}
  {#if away}
    <button type="button" class="down" aria-label={unseen > 0 ? $t('chats.jumpDownN', { n: unseen }) : $t('chats.jumpDown')}
      in:pop={{ spring: true }} out:pop on:click={toEnd}>
      <Icon name="chevronDown" size={16} />
      {#if unseen > 0}{#key unseen}<span class="num flip">{unseen > 99 ? '99+' : unseen}</span>{/key}{/if}
    </button>
  {/if}
</div>
