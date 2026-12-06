<script>
  import { backLayer } from '../back.js';
  import { createEventDispatcher, onDestroy, onMount, tick } from 'svelte';
  import { derived, writable } from 'svelte/store';
  import { fade, fly } from 'svelte/transition';
  import { chatSwitch } from '../motion.js';
  import { refreshLook } from '../stores/look.js';
  import { App, errText, openURL } from '../api.js';
  import { classifyLink, fromWebLink, openLinkDialog } from '../links.js';
  import { chats, messages, chatError, chatNote, activeGroupCalls, send, quotes, thread, fetchQuote, openThread, closeThread, editMessage, channels, activeChannel, mainChannel, loadChannels, refOf } from '../stores/chats.js';
  import { submitDetail } from '../tones.js';
  import { searchChats } from '../stores/search.js';
  import { searchWanted } from '../searchhit.js';
  import { muteCountdown, muteWhen, watchTimeout } from '../timeout.js';
  import { loadChats } from '../stores/chats.js';
  import { offers } from '../platform.js';
  import { isCallActive, startCall, endCall, peerInfo, startDoorRoom } from '../stores/call.store.js';
  import { closedDefault } from '../door.js';
  import { ask } from '../stores/dialog.js';
  import { view } from '../stores/nav.js';
  import { panelHidden, setSelfCard, spaceCardOnScreen } from '../stores/panels.js';
  import { fileError, loadTransfers, pickAndSend } from '../stores/files.js';
  import { savedError } from '../stores/saved.js';
  import { nameOf } from '../stores/people.js';
  import { draftOf, draftsLoaded, keepDraft, sentDraft, dropDrafts } from '../stores/drafts.js';
  import { t, intlLocale } from '../i18n/index.js';
  import Icon from '../components/ui/Icon.svelte';
  import ChatHeader from '../features/chat/ChatHeader.svelte';
  import Achievements from '../features/chat/Achievements.svelte';
  import FindBar from '../features/chat/FindBar.svelte';
  import PinBar from '../features/chat/PinBar.svelte';
  import MessageList from '../features/chat/MessageList.svelte';
  import { lastEditable } from '../album.js';
  import Composer from '../features/chat/Composer.svelte';
  import { fadeUp, DUR } from '../motion.js';
  import ThreadPanel from '../features/chat/ThreadPanel.svelte';
  import MessageMenu from '../features/chat/MessageMenu.svelte';
  import ForwardPicker from '../features/chat/ForwardPicker.svelte';
  import RequestBar from '../features/chat/RequestBar.svelte';
  import ChatInfo from '../features/chat/ChatInfo.svelte';
  import ContactProfile from '../features/chat/ContactProfile.svelte';
  import ChannelBar from '../features/chat/ChannelBar.svelte';
  import OtherRoomBar from '../features/chat/OtherRoomBar.svelte';
  import PanelHost from '../features/chat/PanelHost.svelte';
  import ThreadsList from '../features/chat/ThreadsList.svelte';
  import MembersPanel from '../features/chat/MembersPanel.svelte';
  import { provideChat } from '../features/chat/context.js';
  import ThemeLayers from '../components/ThemeLayers.svelte';
  import '../features/chat/chat.css';

  /** An open chat: it puts the parts of features/chat together and holds what they share. What I may
   *  do here and with each message comes from the core (conv.can, m.can). */
  export let conv;
  /** back: show a back arrow (narrow window, the list is hidden) */
  export let back = false;
  /** stage: a call's stage is in the default slot, between the channels and the chat; chatOpen: the chat
   *  beside it is shown; theatre: the stage takes everything (no channels, no chat) */
  export let stage = false;
  export let chatOpen = true;
  export let theatre = false;

  const dispatch = createEventDispatcher();
  let list;
  let composer;
  let threadPanel;

  // ---- what the parts share ----------------------------------------------------------------------
  const convStore = writable(conv);
  $: convStore.set(conv);
  const byId = derived(messages, ($m) => Object.fromEntries($m.map((m) => [m.id, m])));
  /** A message by id: loaded, or fetched as a quote (null while it is not there). */
  const quoteOf = derived([byId, quotes], ([$byId, $quotes]) => (id) => $byId[id] || $quotes[id] || null);
  /** Who wrote a message, as the screen names them. */
  const authorName = derived([nameOf, convStore, t], ([$nameOf, $conv, $t]) => (m) =>
    m.mine ? $t('chats.You') : $conv.kind === 'group' ? $nameOf(m.sender) : $conv.name);

  provideChat({
    nameOf, quoteOf, authorName,
    goTo: (id) => list?.goTo(id),
    openMenu, startReply, startEdit, showThread,
    fullTime: (ts) => new Date(ts || 0).toLocaleString(intlLocale(), { weekday: 'short', day: 'numeric', month: 'long', year: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' }),
    // a link opens in the system browser, never in this window; an EchoFog link (its https form
    // too) opens here, in the open-link dialog
    openLink: (e, href) => { e.preventDefault(); e.stopPropagation(); if (classifyLink(href)) openLinkDialog(fromWebLink(href)); else openURL(href); },
    dropDraftOf: (id) => { if (editing && editing.id === id) cancelCompose(); },
  });

  // an answer to a message not loaded: fetch the quoted one
  $: $messages.forEach((m) => { if (m.replyTo && !$byId[m.replyTo]) fetchQuote(m.replyTo); });

  // ---- switching chats: panels close, the draft of each chat is kept ------------------------------
  let shownId = '';
  let shownChannel = '';
  let info = false;
  let achievementsOpen = false;
  let threadsOpen = false; // a space's list of threads
  // a space's members by role, at the right of the chat; the choice is remembered
  // without a choice made, the list is open when the chat is wide enough for it
  let membersPref = null;
  try { const v = localStorage.getItem('echofog.membersPanel'); membersPref = v === '1' ? true : v === '0' ? false : null; } catch (_) {}
  $: membersOpen = membersPref ?? (!stage && screenW >= 1400);
  function toggleMembers() {
    membersPref = !membersOpen;
    try { localStorage.setItem('echofog.membersPanel', membersPref ? '1' : '0'); } catch (_) {}
  }
  let menu = null; // { m, anchor }
  let forwarding = null; // the message whose target chat is being chosen
  let text = '';
  let replyTo = null;
  let editing = null;
  let sending = false;
  $: if (conv.id !== shownId) switchTo(conv.id);
  // the draft's key: the chat, and in a space the channel shown
  const draftKey = () => shownId + (shownChannel ? '/' + shownChannel : '');
  function switchTo(id) {
    keepDraft(draftKey(), { text, replyTo, editing });
    shownId = id;
    shownChannel = '';
    ({ text, replyTo, editing } = draftOf(id));
    composer?.resetTone(); // a tone chosen here does not follow into the next chat
    info = false;
    menu = null;
    closeSearch();
  }
  onDestroy(() => keepDraft(draftKey(), { text, replyTo, editing }));
  // the chat is gone (the saved list, back, another chat): its column is gone too, and the rail takes
  // its own card back
  onDestroy(() => setSelfCard('space', false));
  $: loadTransfers(conv.kind === 'direct' ? conv.peerId : '');

  // ---- composing ---------------------------------------------------------------------------------
  async function submit(e = {}) {
    // the composer hands over the text without the quick-input prefix and the tone it chose
    const { text: outgoing, metadata } = submitDetail(e.detail, text);
    if (!outgoing || sending || (!editing && slowLeft > 0)) return;
    sending = true;
    const from = draftKey();
    const written = text;
    let ok;
    if (editing) {
      ok = editing.text === outgoing || (await editMessage(editing.id, outgoing));
      if (ok) editing = null;
    } else {
      const { mentions, mentionAll } = e.detail || {};
      ok = await send(outgoing, { replyTo: replyTo ? replyTo.id : '', metadata, mentions, mentionAll });
      if (ok) composer?.forgetSent();
      if (ok && from === draftKey()) {
        replyTo = null;
        composer?.resetTone(); // only a sent message takes the tone of the next one
      }
    }
    if (ok) {
      // another chat may have been opened meanwhile: what is written there stays
      if (from === draftKey()) text = '';
      else sentDraft(from, written);
    }
    sending = false;
  }

  function startReply(m) {
    menu = null;
    editing = null;
    replyTo = m;
    composer?.focus();
  }

  function startEdit(m) {
    menu = null;
    if (m.thread) {
      threadPanel?.edit(m);
      return;
    }
    replyTo = null;
    editing = m;
    text = m.text;
    composer?.focus();
  }

  function cancelCompose() {
    if (editing) text = '';
    editing = null;
    replyTo = null;
  }

  function editLast(e) {
    const mine = lastEditable($messages);
    if (mine) {
      e.detail.preventDefault();
      startEdit(mine);
    }
  }

  async function showThread(m) {
    menu = null;
    info = false;
    await openThread(m.id);
  }

  function openMenu(e, m) {
    if (m.system) return;
    if (e.type === 'contextmenu' && e.target.closest('a')) return; // a link keeps its own menu
    e.preventDefault();
    // a right click opens the menu at its point (inside the window); the "more" button at its anchor
    menu = { m, anchor: e.currentTarget.closest('.msg, .comment') || e.currentTarget, point: e.type === 'contextmenu' ? { x: e.clientX, y: e.clientY } : null };
  }

  function toggleThreads() {
    threadsOpen = !threadsOpen;
    if (threadsOpen) { info = false; closeThread(); }
  }

  function toggleInfo() {
    info = !info;
    if (info) threadsOpen = false;
    if (info) closeThread();
  }

  async function call(video) {
    if (conv.kind === 'direct') {
      startCall({ alias: conv.name, peerId: conv.peerId, pubKey: conv.pubKey, chatId: conv.id }, video);
      return;
    }
    try {
      // a call already going on in the group is joined; only without one a new call starts (and rings)
      let c = $activeGroupCalls[conv.id] || (await App.ActiveGroupCall(conv.groupId));
      if (!c || !c.callId) c = await App.StartGroupCall(conv.groupId);
      startCall({ alias: conv.name, callId: c.callId, coordinator: c.coordinator, chatId: conv.id }, video);
    } catch (err) {
      chatError.set(errText(err, $t('chats.err.call')));
    }
  }
  // a space's voice room: its call is joined (or started, without ringing anybody)
  // one click on a room joins it; inside another call or room that call is left first, after asking
  async function joinRoom(room) {
    if ($isCallActive) {
      const ok = await ask({ message: $t('chats.switchRoom', { name: room.name }), confirm: $t('chats.switchRoomYes'), cancel: $t('common.cancel') });
      if (!ok) return;
      await endCall();
    }
    try {
      if (closedDefault(conv.groupId, room.id)) {
        // a room this device starts closed: its call has a door (a call going on is joined as it is)
        await startDoorRoom({ groupId: conv.groupId, room: room.id, alias: `${conv.name} · ${room.name}`, chatId: conv.id });
        return;
      }
      const c = await App.StartRoomCall(conv.groupId, room.id);
      startCall({ alias: `${conv.name} · ${room.name}`, callId: c.callId, coordinator: c.coordinator, chatId: conv.id, room: room.id }, false);
    } catch (err) {
      chatError.set(errText(err, $t('chats.err.call')));
    }
  }
  $: shownChan = $activeChannel ? $channels.find((c) => c.id === $activeChannel) || null : null;
  $: channelName = shownChan ? shownChan.name : '';
    // in a channel only managers post to, the others comment; a channel's overrides can also let a
  // role post there that may not elsewhere, or keep it from posting
  $: mutedUntil = conv.can?.mutedUntil || 0;
  // my timeout: the seconds left of it; when it runs out nothing arrives from the core, so the rights are read again
  let muteSecs = 0;
  let stopMute = () => {};
  function watchMute(until) {
    stopMute();
    stopMute = watchTimeout(until, (s) => (muteSecs = s), () => { loadChats(); loadChannels(); });
  }
  $: watchMute(mutedUntil);
  onDestroy(() => stopMute());
  // a narrow chat area: a space's column of channels slides out over the chat when asked for, and
  // goes once a channel is picked
  let screenW = 1200;
  let chansOpen = false;
  $: compact = conv.kind === 'group' && screenW > 0 && screenW < (stage ? 900 : 680);
  // beside a call the chat is a sheet over the stage when the area is narrow
  $: sheet = stage && screenW > 0 && screenW < 1000;
  $: if (!compact) chansOpen = false;
  $: $activeChannel, conv.id, (chansOpen = false);
  // a space's column of channels carries the "you" card too, so the rail leaves its card away while
  // that column is on screen: over the chat when the area is narrow, else once its strip is pinned open
  $: spaceHidden = panelHidden.space;
  $: setSelfCard('space', spaceCardOnScreen($view, conv.kind, (!compact || chansOpen) && !(stage && theatre) && (compact || !$spaceHidden)));
  // slow mode: how long until my next message here may go (who moderates is not held back); the
  // core holds it back too, this only shows it
  let now = Date.now();
  let slowTick = null;
  $: slowSecs = conv.kind === 'group' && !conv.can?.slowFree ? (shownChan ? shownChan.slowSecs : $mainChannel.slowSecs) || 0 : 0;
  $: lastMine = slowSecs ? Math.max(0, ...$messages.filter((m) => m.mine && !m.system).map((m) => m.ts || 0)) : 0;
  $: if ($messages) now = Date.now();
  $: slowLeft = slowSecs && lastMine ? Math.min(slowSecs, Math.max(0, Math.ceil(slowSecs - (now - lastMine) / 1000))) : 0;
  const tickNow = () => (now = Date.now());
  function slowTimer(left) {
    if (left > 0 && !slowTick) slowTick = setInterval(tickNow, 1000);
    else if (left <= 0 && slowTick) { clearInterval(slowTick); slowTick = null; }
  }
  $: slowTimer(slowLeft);
  onDestroy(() => slowTick && clearInterval(slowTick));
  const clock = (s) => (s >= 60 ? `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}` : `${s}`);
  $: canPost = shownChan ? shownChan.canSend !== false : conv.kind === 'group' && $mainChannel.canSend !== undefined ? $mainChannel.canSend : conv.can.send;
  $: if ($thread) threadsOpen = false;
  // a draft per channel: switching channels keeps what was being written in each
  $: if ($activeChannel !== shownChannel) {
    keepDraft(draftKey(), { text, replyTo, editing });
    shownChannel = $activeChannel;
    ({ text, replyTo, editing } = draftOf(draftKey()));
  }
  // drafts that came from the core after the chat was on screen fill its field, if nothing is written there
  $: $draftsLoaded, adopt();
  function adopt() {
    if (!text && !replyTo && !editing) ({ text, replyTo, editing } = draftOf(draftKey()));
  }
  // saved as it is typed (after both switches above, so that the key and the field agree)
  $: noteDraft(text, replyTo, editing);
  function noteDraft(text, replyTo, editing) {
    keepDraft(draftKey(), { text, replyTo, editing });
  }
  // an answer brought back from a restart has the message's ID only: the message is shown when it is there
  $: shownReply = replyTo && ($byId[replyTo.id] || $quotes[replyTo.id] || replyTo);
  $: if (replyTo && !$byId[replyTo.id]) fetchQuote(replyTo.id);
  $: groupCall = conv.kind === 'group' ? $activeGroupCalls[conv.id] : null;
  $: inThisCall = $isCallActive && $peerInfo.chatId === conv.id;

  // ---- search inside the chat --------------------------------------------------------------------
  let searching = false;
  let query = '';
  let findBar;
  let cur = -1; // index into matches (oldest first); a new search starts at the newest
  let lastQ = '';
  $: q = searching ? query.trim().toLowerCase() : '';
  // the matches come from the core, which looks through the whole log of the chat (or channel), not only the loaded
  // part; a match that is not loaded yet is paged to when the reader steps to it
  let matches = []; // message ids, oldest first
  let findTimer;
  let findSeq = 0;
  $: scheduleFind(q, conv.id, $activeChannel);
  function scheduleFind(word) {
    clearTimeout(findTimer);
    lastQ = word;
    findSeq++;
    if (!searchWanted(word)) { matches = []; cur = -1; return; }
    findTimer = setTimeout(runFind, 180);
  }
  async function runFind() {
    const mine = findSeq;
    const ref = { ...refOf(conv), channel: $activeChannel || '' };
    const ids = [];
    try {
      let cursor = '';
      for (let i = 0; i < 5; i++) { // up to 500 matches: more are not stepped through
        const page = await searchChats(ref, query, cursor, 100);
        ids.push(...page.hits.map((h) => h.msg.id));
        cursor = page.next;
        if (!cursor) break;
      }
    } catch (_) { /* the core could not be asked: no matches */ }
    if (mine !== findSeq) return; // the query changed meanwhile
    matches = ids.reverse();
    cur = matches.length - 1;
    if (cur >= 0) list?.goTo(matches[cur]);
  }
  $: currentMatch = cur >= 0 ? matches[cur] : '';
  async function openSearch() {
    if (searching) { findBar?.focus(); return; }
    searching = true;
    await tick();
  }
  function closeSearch() {
    clearTimeout(findTimer);
    findSeq++;
    matches = [];
    searching = false;
    query = '';
    cur = -1;
  }
  function step(dir) {
    if (!matches.length) return;
    cur = (cur + dir + matches.length) % matches.length;
    list?.goTo(matches[cur]);
  }
  function windowKey(e) {
    if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === 'f') { e.preventDefault(); openSearch(); }
  }

  // ---- files -------------------------------------------------------------------------------------
  onMount(() => {
    refreshLook(); // the feed background of this chat (a parchment one, say) is what the ink of an own colour is worked out against
  });
  // an ended line (removed, banned): it leaves the list, by the person's word only
  // the request is sent again: the maker decides, we say nothing of the reason
  async function resendJoin() {
    try {
      await App.RetryPendingJoins();
      await loadChats();
    } catch (err) {
      chatError.set(errText(err));
    }
  }
  async function forgetEnded() {
    try {
      await App.ForgetGroup(conv.groupId);
      dropDrafts(conv.id);
      await loadChats();
    } catch (err) {
      chatError.set(errText(err));
    }
  }

  // the phone's Back closes what this chat has open before the chat itself. A space's settings are a
  // window (ui/Modal) and the menu of a message is a popover: they answer for themselves
  const profileBack = backLayer(toggleInfo);
  const findBack = backLayer(closeSearch);
  const listBack = backLayer(() => (threadsOpen = false));
  const threadBack = backLayer(closeThread);
  const channelsBack = backLayer(() => (chansOpen = false));
  const membersBack = backLayer(toggleMembers);
  $: profileBack.set(info && conv.kind === 'direct');
  $: findBack.set(searching);
  $: listBack.set(threadsOpen && !info && !$thread);
  $: threadBack.set(!!$thread && !info);
  $: channelsBack.set(compact && chansOpen);
  $: membersBack.set(conv.kind === 'group' && membersOpen && screenW < 1000 && !info && !$thread && !threadsOpen);
  onDestroy(() => [profileBack, findBack, listBack, threadBack, channelsBack, membersBack].forEach((l) => l.destroy()));
</script>

<svelte:window on:keydown={windowKey} />

<div class="chat-screen" use:chatSwitch={{ id: conv.id, order: $chats.map((c) => c.id) }} class:compact class:stage class:sheet class:chat-off={stage && (!chatOpen || theatre)} class:theatre={stage && theatre} bind:clientWidth={screenW}>
  {#if conv.kind === 'group' && (!compact || chansOpen) && !(stage && theatre)}
    {#if compact}
      <ChannelBar {conv} on:room={(e) => joinRoom(e.detail)} on:settings={() => { info = true; threadsOpen = false; chansOpen = false; }} />
    {:else}
      <PanelHost kind="space" label={$t('panel.pin')}>
        <ChannelBar {conv} on:room={(e) => joinRoom(e.detail)} on:settings={() => { info = true; threadsOpen = false; chansOpen = false; }} />
      </PanelHost>
    {/if}
  {/if}
  {#if compact && chansOpen}
    <!-- svelte-ignore a11y-click-events-have-key-events a11y-no-static-element-interactions -->
    <div class="chan-scrim" transition:fade={{ duration: 150 }} on:click={() => (chansOpen = false)}></div>
  {/if}
  <OtherRoomBar {conv} />
  {#if stage}<div class="stage-slot"><slot {compact} toggleChannels={() => (chansOpen = !chansOpen)} /></div>{/if}
  <div class="main" data-drop-here>
    <ChatHeader {conv} {back} channelsButton={compact} on:channels={() => (chansOpen = !chansOpen)} {searching} info={conv.kind === 'group' ? membersOpen : info} {threadsOpen} channel={shownChan} on:back={() => dispatch('back')} on:info={() => (conv.kind === 'group' ? toggleMembers() : toggleInfo())} on:threads={toggleThreads}
      on:search={() => (searching ? closeSearch() : openSearch())} on:call={(e) => call(e.detail)} on:achievements={() => (achievementsOpen = true)} />

    {#if achievementsOpen}
      <Achievements on:close={() => (achievementsOpen = false)} />
    {/if}

    {#if searching}
      <FindBar bind:this={findBar} bind:query count={matches.length} index={cur} active={!!q} on:step={(e) => step(e.detail)} on:close={closeSearch} />
    {/if}

    <PinBar chatId={conv.id} canPin={conv.can.pin} />

    {#if conv.kind === 'group' && conv.ended}
      <div class="small upg ended"><span>{$t('chats.ended.' + conv.ended)}</span> <button class="ghost small" on:click={forgetEnded}>{$t('chats.forget')}</button></div>
    {:else if conv.kind === 'group' && conv.pending && conv.pendingExpired}
      <!-- the term is over and nobody answered: neutral, the reason is not told -->
      <div class="small upg pending"><Icon name="clock" size={14} /> <span>{$t('chats.pending.expired')}</span> <button class="ghost small" on:click={resendJoin}>{$t('chats.resend')}</button></div>
    {:else if conv.kind === 'group' && conv.pending}
      <div class="small upg pending"><Icon name="clock" size={14} /> <span>{$t('chats.pending.' + conv.pending)}</span></div>
    {:else if conv.kind === 'group' && !conv.upgraded}
      <p class="small upg">{$t('chats.groupNotUpgraded')}</p>
    {/if}
    {#if conv.requests}
      <button class="small upg reqs-bar" on:click={() => (info = true)}><Icon name="userPlus" size={14} /> {$t('chats.req.waiting', { n: conv.requests })}</button>
    {/if}

    <MessageList bind:this={list} {conv} {q} {matches} {currentMatch} broadcast={!!shownChan?.broadcast} />

    <!-- who is typing: shown when the core reports it (conv.typing, a list of names); nothing otherwise -->
    {#if conv.typing && conv.typing.length}
      <div class="typing" aria-live="polite" transition:fadeUp={{ y: 4, duration: DUR('--dur-fast') }}><span class="dots" aria-hidden="true"><i></i><i></i><i></i></span>{conv.typing.length === 1 ? $t('chats.typing.one', { name: conv.typing[0] }) : $t('chats.typing.many', { names: conv.typing.join(', ') })}</div>
    {/if}

    {#if groupCall && !inThisCall && offers('groupCall')}
      <div class="callbar" transition:fly={{ y: -6, duration: 200 }}>
        <span class="pulse"></span>
        <span class="small">{$t('chats.callActive')}</span>
        <button class="primary small with-icon" on:click={() => call(false)} disabled={$isCallActive}><Icon name="phone" size={14} /> {$t('chats.joinCall')}</button>
      </div>
    {/if}

    {#if $chatError}<p class="error small bar" transition:fly={{ y: 6, duration: 200 }}>{$chatError}</p>{/if}
    {#if $chatNote}<p class="muted small bar" transition:fly={{ y: 6, duration: 200 }}>{$chatNote}</p>{/if}
    {#if $fileError}<p class="error small bar" transition:fly={{ y: 6, duration: 200 }}>{$fileError}</p>{/if}
    {#if $savedError}<p class="error small bar" transition:fly={{ y: 6, duration: 200 }}>{$savedError}</p>{/if}

    {#if conv.kind === 'direct'}<RequestBar {conv} />{/if}

    {#if conv.kind === 'direct' && conv.blocked}
      <!-- no composer: a blocked person gets nothing either way -->
    {:else if conv.kind === 'group' && conv.ended}
      <p class="small muted bar ro"><Icon name="lock" size={14} /> {$t('chats.ended.' + conv.ended)}</p>
    {:else if conv.kind === 'group' && conv.pending}
      <p class="small muted bar ro"><Icon name="clock" size={14} /> {$t('chats.pending.short')}</p>
    {:else if muteSecs > 0}
      <p class="small muted bar ro"><Icon name="clock" size={14} /> {$t('chats.to.mine', { when: muteWhen(mutedUntil, Date.now(), intlLocale()), left: muteCountdown(muteSecs) })}</p>
    {:else if !canPost}
      <p class="small muted bar ro"><Icon name="lock" size={14} /> {shownChan?.broadcast ? $t('chats.broadcastNote') : conv.can.send ? $t('chats.readOnlyChannelNote') : $t('chats.readOnly')}</p>
    {:else}
      {#if slowLeft > 0 && !editing}
        <p class="small muted bar slow" transition:fly={{ y: 6, duration: DUR('--dur') }}><Icon name="clock" size={14} /> {$t(slowLeft >= 60 ? 'chats.slowWaitMin' : 'chats.slowWait', { t: clock(slowLeft) })}</p>
      {/if}
      <Composer bind:this={composer} {conv} bind:text replyTo={shownReply} {editing} replyName={shownReply ? $authorName(shownReply) : ''}
        files={conv.can.files} busy={sending || (!editing && slowLeft > 0)}
        placeholder={conv.kind === 'group' ? $t('chats.writeIn', { name: channelName || $t('chats.mainChannel') }) : $t('chats.writeMessage')}
        on:submit={submit} on:cancel={cancelCompose} on:editlast={editLast} on:attach={() => slowLeft > 0 || pickAndSend(conv, $activeChannel)} on:goto={(e) => list?.goTo(e.detail)} />
    {/if}
  </div>

  {#if info}
    {#if conv.kind === 'direct'}
      <ContactProfile {conv} on:close={toggleInfo} on:call={(e) => call(e.detail)} />
    {:else}
      <ChatInfo {conv} windowed on:close={toggleInfo} />
    {/if}
  {/if}

  {#if conv.kind === 'group' && membersOpen && !info && !$thread && !threadsOpen}
    <MembersPanel {conv} float={screenW < 1000 || stage} on:close={toggleMembers} on:settings={() => { info = true; threadsOpen = false; }} />
  {/if}

  {#if threadsOpen && !info && !$thread}
    <ThreadsList on:close={() => (threadsOpen = false)} />
  {/if}

  {#if $thread && !info}
    <ThreadPanel bind:this={threadPanel} {conv} />
  {/if}

  {#if menu}
    <MessageMenu {conv} m={menu.m} anchor={menu.anchor} point={menu.point} on:close={() => (menu = null)} on:forward={(e) => (forwarding = e.detail)} />
  {/if}
  {#if forwarding}
    <ForwardPicker m={forwarding} on:close={() => (forwarding = null)} />
  {/if}
  <ThemeLayers zone="chat" />
</div>
