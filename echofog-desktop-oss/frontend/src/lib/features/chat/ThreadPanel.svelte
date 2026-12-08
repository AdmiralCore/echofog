<script>
  import { onDestroy } from 'svelte';
  import { slideXOpen, slideXClose } from '../../motion.js';
  import { thread, closeThread, send, editMessage, react, preview, fetchQuote, setThreadTitle } from '../../stores/chats.js';
  import { draftOf, draftsLoaded, keepDraft, sentDraft } from '../../stores/drafts.js';
  import { me } from '../../stores/session.js';
  import { time } from '../../format.js';
  import { highlight } from '../../mentions.js';
  import { atNames, mentionPeople, withNames } from '../../stores/mentionPeople.js';
  import { linkify, linkHost } from '../../linkify.js';
  import { t, lang } from '../../i18n/index.js';
  import Avatar from '../../components/ui/Avatar.svelte';
  import Icon from '../../components/ui/Icon.svelte';
  import Composer from './Composer.svelte';
  import VoiceNote from './VoiceNote.svelte';
  import { parseVoice } from '../../voice.js';
  import { useChat, stateOf } from './context.js';
  import { deliveryText } from '../../delivery.js';
  import { submitDetail } from '../../tones.js';
  import { errText } from '../../api.js';
  import { followThread, followedRoots } from '../../chatnotify.js';
  import { threadFollowed } from '../../notifychoices.js';

  // the thread's follow switch (WIRE-CHAT-NOTIFY-1b): followed when its root is among the chat's followed roots
  let followed = false;
  let followErr = '';
  let followSeq = 0; // a reading that is overtaken by a newer one (or a toggle) does not show its stale state
  $: loadFollowed(conv, $thread && $thread.root);
  async function loadFollowed(c, r) {
    const seq = ++followSeq;
    followErr = '';
    if (!c || !r) { followed = false; return; }
    try {
      const list = await followedRoots(c.ref);
      if (seq === followSeq) followed = threadFollowed(list, r);
    } catch (e) {
      if (seq === followSeq) { followed = false; followErr = errText(e); }
    }
  }
  async function toggleFollow() {
    const r = $thread && $thread.root;
    if (!r) return;
    const seq = ++followSeq;
    followErr = '';
    try {
      await followThread(conv.ref, r, !followed);
      if (seq === followSeq) followed = !followed;
    } catch (e) {
      if (seq === followSeq) followErr = errText(e); // the node refused: shown, the switch keeps its state
    }
  }

  /** The comments under a message, and where to write one. */
  export let conv;

  const chat = useChat();
  const { quoteOf, authorName, nameOf } = chat;
  let composer;
  let text = '';
  let editing = null;
  let sending = false;

  // the panel slides out after the thread closed: it keeps showing the last comments meanwhile
  let comments = [];
  $: if ($thread) comments = $thread.messages;
  $: root = $thread ? $quoteOf($thread.root) : root;
  $: if ($thread && !root) fetchQuote($thread.root);

  // the draft of each thread is kept apart, and the field takes the cursor when a thread opens
  let key = '';
  $: switchTo($thread ? conv.id + '#' + $thread.root : '');
  function switchTo(k) {
    if (k === key) return;
    keepDraft(key, { text, editing });
    key = k;
    const d = draftOf(k);
    text = d.text;
    editing = d.editing;
    composer?.resetTone(); // a tone chosen in one thread does not follow into another
  }
  // drafts that came from the core late fill an empty field
  $: $draftsLoaded, adopt();
  function adopt() {
    if (key && !text && !editing) ({ text, editing } = draftOf(key));
  }
  // saved as it is typed (after the switch above, so that the key and the field agree)
  $: noteDraft(text, editing);
  function noteDraft(text, editing) {
    keepDraft(key, { text, editing });
  }
  // the field takes the cursor once it is there, and again for every other thread opened
  let focusedKey = '';
  $: if (composer && key && key !== focusedKey) {
    focusedKey = key;
    composer.focus();
  }
  onDestroy(() => keepDraft(key, { text, editing }));

  // the thread's name: its root's author or a moderator names it (in a group)
  let naming = false;
  let titleText = '';
  $: canName = conv.kind === 'group' && root && !root.deleted && root.can && root.can.delete;
  function startNaming() {
    naming = true;
    titleText = root.threadTitle || '';
  }
  async function saveTitle() {
    const r = root;
    naming = false;
    if (r && titleText.trim() !== (r.threadTitle || '')) await setThreadTitle(r.id, titleText.trim());
  }

  /** Starts changing a comment of mine. */
  export function edit(m) {
    editing = m;
    text = m.text;
    composer?.focus();
  }

  async function submit(e = {}) {
    // the composer hands over the text without the quick-input prefix and the tone it chose
    const { text: outgoing, metadata } = submitDetail(e.detail, text);
    if (!outgoing || sending || !$thread) return;
    sending = true;
    const from = key;
    const written = text;
    const wasEditing = !!editing;
    const { mentions, mentionAll } = e.detail || {};
    const ok = editing
      ? editing.text === outgoing || (await editMessage(editing.id, outgoing))
      : await send(outgoing, { threadRoot: $thread.root, metadata, mentions, mentionAll });
    if (ok && !wasEditing) composer?.forgetSent();
    if (ok && from === key) {
      text = '';
      editing = null;
      if (!wasEditing) composer?.resetTone(); // only a sent comment takes the tone of the next one
    } else if (ok) sentDraft(from, written);
    sending = false;
  }
</script>

<aside class="info thread" in:slideXOpen={{ x: 40 }} out:slideXClose={{ x: 40 }}>
  <div class="info-head">
    {#if naming}
      <form class="grow th-title-form" on:submit|preventDefault={saveTitle}>
        <!-- svelte-ignore a11y-autofocus -->
        <input bind:value={titleText} maxlength="100" placeholder={$t('chats.threadName')} autofocus on:blur={saveTitle} on:keydown={(e) => e.key === 'Escape' && (naming = false)} />
      </form>
    {:else}
      <span class="eyebrow grow th-title">{root && root.threadTitle ? root.threadTitle : $t('chats.threadTitle')}</span>
      <button class="ghost small" class:on={followed} aria-pressed={followed} on:click={toggleFollow}>{$t('chatnotify.follow')}</button>{#if followErr}<span class="small danger-text" role="alert">{followErr}</span>{/if}
      {#if canName}<button class="icon tiny" title={$t('chats.threadName')} aria-label={$t('chats.threadName')} on:click={startNaming}><Icon name="edit" size={14} /></button>{/if}
    {/if}
    <button class="icon" aria-label={$t('common.close')} on:click={closeThread}><Icon name="close" size={17} /></button>
  </div>
  {#if root}
    <button class="root" on:click={() => chat.goTo(root.id)}>
      <b class="small">{$authorName(root)}</b>
      <span>{root.deleted ? $t('chats.deletedMsg') : preview(root)}</span>
      <span class="faint small">{time(root.ts, $lang)}</span>
    </button>
  {/if}
  <div class="comments">
    {#each comments as c (c.id)}
      <!-- svelte-ignore a11y-no-static-element-interactions -->
      <div class="comment" class:mine={c.mine} data-cid={c.id} on:contextmenu={(e) => chat.openMenu(e, c)}>
        <Avatar id={c.mine ? $me.id : c.sender} name={$authorName(c)} size={28} />
        <div class="grow c-body">
          <div class="c-head small"><b>{$authorName(c)}</b><span class="faint">{time(c.ts, $lang)}{#if c.edited && !c.deleted}{' · '}{$t('chats.edited')}{/if}</span>
            <button class="more" title={$t('chats.msgActions')} aria-label={$t('chats.msgActions')} on:click={(e) => chat.openMenu(e, c)}><Icon name="chevronDown" size={14} /></button>
          </div>
          {#if c.deleted}
            <span class="gone-text small">{$t('chats.deletedMsg')}</span>
          {:else if parseVoice(c)}
            <VoiceNote m={c} {conv} />
          {:else}
            <span class="text">{#each withNames(highlight(linkify(c.text), c, atNames(c, $nameOf, $mentionPeople[conv.id])), c, $nameOf, $me.id, $t('chats.You')) as p}{#if p.href}<a href={p.href} title={linkHost(p.href)} rel="noreferrer noopener" on:click={(e) => chat.openLink(e, p.href)}>{p.text}</a>{:else if p.mention}<span class="at" class:me={c.mentioned}>{p.text}</span>{:else}{p.text}{/if}{/each}</span>
          {/if}
          {#if !c.deleted && c.reactions.length}
            <div class="reactions">
              {#each c.reactions as r (r.emoji)}
                <button class="rx" class:on={r.mine} disabled={!c.can.react} on:click={() => react(c.id, r.emoji, !r.mine)}>{r.emoji}<span>{r.count}</span></button>
              {/each}
            </div>
          {/if}
          {#if c.mine && conv.kind === 'direct' && c.pending}<span class="small faint">{deliveryText($t, stateOf(c), c.reason, 'note')}</span>{/if}
        </div>
      </div>
    {:else}
      <p class="small faint">{$t('chats.noComments')}</p>
    {/each}
  </div>
  {#if conv.can.send}
    <Composer bind:this={composer} {conv} bind:text {editing} thread busy={sending} placeholder={$t('chats.writeComment')}
      on:submit={submit} on:cancel={() => { editing = null; text = ''; }} on:escape={closeThread} on:goto={(e) => chat.goTo(e.detail)} />
  {/if}
</aside>

<style>
  .at { font-weight: 700; }
  .at.me { background: var(--accent-soft); border-radius: 4px; }
  .th-title { text-transform: none; letter-spacing: 0; font-size: 14px; color: var(--text); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .th-title-form input { padding: 6px 10px; font-size: 14px; }
</style>
