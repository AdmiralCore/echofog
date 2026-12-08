<script>
  import { createEventDispatcher, onMount, tick } from 'svelte';
  import { watchWidth } from '../../autogrow.js';
  import { slide } from 'svelte/transition';
  import { activeChannel, preview, send, sendPoll, thread as threadStore } from '../../stores/chats.js';
  import { t, tr } from '../../i18n/index.js';
  import Icon from '../../components/ui/Icon.svelte';
  import Menu from '../../components/ui/Menu.svelte';
  import Doodle from './Doodle.svelte';
  import PollCompose from './PollCompose.svelte';
  import VoiceButton from './VoiceButton.svelte';
  import { encodeDoodle } from '../../doodles.js';
  import { TONES, drawingCaption, outgoing, toneMetadata, withTone } from '../../tones.js';
  import { toneGlyph, toneLabelKey } from '../../toneregistry.js';
  import ToneText from '../../components/ToneText.svelte';
  import { motionReduced, reducedMotionPreferred, reduceMotionPref } from '../../stores/feed.js';
  import { reduced, wow, DUR } from '../../motion.js';
  import { canPick, collect, findQuery, insert, keyAction, matches, prune } from '../../mentions.js';
  import { loadPeople, mentionPeople, pickedFor } from '../../stores/mentionPeople.js';
  import { isV2 } from '../../stores/protocol.js';
  import { useChat } from './context.js';

  /** Where a message or a comment is written: the text, the answer or edit under way, a file. */
  export let text = '';
  export let replyTo = null; // the message answered
  export let editing = null; // my message whose text is changing
  export let replyName = ''; // who is answered
  export let placeholder = '';
  export let files = false; // offer to attach a file
  export let thread = false; // the composer of a thread panel
  export let busy = false;
  export let conv = null; // the chat written in: "@" offers its people

  const dispatch = createEventDispatcher();
  let input;
  let drawing = false;
  let doodleError = '';
  let polling = false; // the form of a new poll is open
  let pollBusy = false;
  let pollError = '';
  let tone = ''; // the tone of the next message ('' ordinary), docs/protocol/v2/tones.md

  $: if (editing) { drawing = false; polling = false; }
  $: if (editing) tone = '';
  // two presses: the tone button opens this list, a pick chooses one
  $: toneItems = [
    { id: '', label: $t('chats.tone.none'), icon: 'message' },
    { separator: true },
    ...TONES.map((name) => ({ id: name, tone: name, glyph: toneGlyph(name), label: $t(toneLabelKey(name)), hint: name === tone ? '✓' : '' })),
  ];

  $: tonesStill = $reduced || motionReduced(reducedMotionPreferred(), $reduceMotionPref); // the previews in the list
  // ---- mentions: "@" and letters offer the people of the chat (protocol 2) ----------------------------
  const nameStore = useChat()?.nameOf || { subscribe: (run) => (run(() => ''), () => {}) };
  let caret = 0;
  let focused = false;
  let closedAt = -1; // the "@" whose list Esc closed
  let index = 0;
  let limitNote = false;
  $: query = $isV2 && conv && !editing ? findQuery(text, caret) : null;
  $: asking = query ? conv.id : '';
  $: if (asking) loadPeople(conv, $nameStore);
  $: if (!query) closedAt = -1;
  $: rows = query && focused && query.start !== closedAt
    ? matches($mentionPeople[conv.id], query.query, { all: conv.kind === 'group' && !!conv.can?.mentionAll })
    : [];
  $: typed = query ? query.start + ':' + query.query : '';
  $: typed, ((index = 0), (limitNote = false));
  const track = () => (caret = input.selectionStart);
  // every field picks for itself: a chat, a channel of a space and a thread each have a draft of their own
  const picks = () => pickedFor(thread && $threadStore ? conv.id + '#' + $threadStore.root : conv.id + ($activeChannel ? '/' + $activeChannel : ''));
  // what went out with the last send, kept until the chat says it is sent: a failed one keeps its picks
  let going = null;
  function leaving() {
    if (conv && $isV2) going = { from: picks(), labels: [...picks().keys()] };
  }
  /** Forgets the picks of the message that went out: the chat calls it once it is sent. */
  export function forgetSent() {
    for (const label of going?.labels || []) going.from.delete(label);
    going = null;
  }
  // only what the person types forgets a pick: the text also changes when another chat's draft comes in
  function typedIn() {
    if (conv && $isV2) prune(input.value, picks());
  }
  const named = (body) => (conv && $isV2 ? collect(body, picks()) : { mentions: [], mentionAll: false });

  async function pick(row) {
    if (!query) return;
    const picked = picks();
    if (!canPick(text, picked, row.id)) {
      limitNote = true;
      return;
    }
    const next = insert(text, query, caret, row.label);
    picked.set(row.label, row.id);
    text = next.text;
    caret = next.caret;
    await tick();
    input.focus();
    input.setSelectionRange(next.caret, next.caret);
    grow();
  }

  /** Sends a drawing as a new message: layer 0 of a chain, with the typed text as its caption. */
  async function sendDoodle(e) {
    doodleError = '';
    let meta;
    try {
      meta = encodeDoodle({ layer: 0, strokes: e.detail.strokes });
    } catch (_) {
      doodleError = tr('chats.doodleTooBig');
      return;
    }
    // the caption is the message's text: the quick input applies to it as to any text
    const { caption, tone: picked } = drawingCaption(text, tone, tr('chats.doodleFallback'));
    leaving();
    const sent = await send(caption, {
      replyTo: replyTo ? replyTo.id : '',
      threadRoot: thread && $threadStore ? $threadStore.root : '',
      metadata: picked ? withTone(meta, picked) : meta,
      ...named(caption),
    });
    if (sent) {
      forgetSent();
      drawing = false;
      text = '';
      tone = '';
    }
  }

  /** Sends a poll: the form closes when it is out. */
  async function sendThePoll(e) {
    pollBusy = true;
    pollError = '';
    const why = await sendPoll(e.detail, { replyTo: replyTo ? replyTo.id : '' });
    pollBusy = false;
    if (why) pollError = why;
    else {
      polling = false;
      if (replyTo) dispatch('cancel');
    }
  }

  /** Puts the cursor in the field. */
  export async function focus() {
    await tick();
    grow();
    input?.focus();
  }

  // the field grows with its text up to a few lines (about six); the height moves from the old one to the new
  // one, unless motion is off
  export function grow() {
    if (!input) return;
    const prev = input.offsetHeight;
    input.style.transition = 'none';
    input.style.height = 'auto';
    const next = Math.min(input.scrollHeight, 160);
    if ($reduced || !prev || prev === next) {
      input.style.height = next + 'px';
      input.style.transition = '';
      return;
    }
    input.style.height = prev + 'px';
    void input.offsetHeight; // the old height is applied before the new one is set
    input.style.transition = '';
    input.style.height = next + 'px';
  }

  // sending: the text gives a little and the button kicks (short, and only where the "wow" is allowed)
  let squeeze = false;
  let kick = false;
  let sendTimer = 0;
  function sent() {
    if ($reduced) return;
    squeeze = true;
    kick = $wow;
    clearTimeout(sendTimer);
    sendTimer = setTimeout(() => { squeeze = false; kick = false; }, DUR('--dur-fast'));
  }
  $: text, tick().then(grow);
  // a box measured while the chat is still being laid out is measured again once it has its width
  onMount(() => watchWidth(input, grow));

  /** Takes the tone of the next message back: the chat calls it once the message has gone out. */
  export function resetTone() {
    tone = '';
  }

  function submit() {
    if (!text.trim() || busy) return;
    if (editing) {
      dispatch('submit', { text, metadata: '' });
      return;
    }
    // a quick input wins over the menu: the person typed it just now
    const next = outgoing(text, tone);
    sent();
    leaving();
    const who = conv && $isV2 ? collect(next.text, picks()) : { mentions: [], mentionAll: false };
    dispatch('submit', { text: next.text, metadata: next.tone ? toneMetadata(next.tone) : '', ...who });
    // the tone stays until the chat says the message is sent: a failed send keeps it for another try
  }

  function keydown(e) {
    // an open list of people takes its keys first
    const act = e.isComposing || (e.key === 'Enter' && e.shiftKey) ? null : keyAction(e.key, index, rows.length);
    if (act) {
      e.preventDefault();
      e.stopPropagation();
      if (act.type === 'move') index = act.index;
      else if (act.type === 'pick') pick(rows[index]);
      else {
        // Esc says the name under it is no mention: its pick goes, unless the words stand elsewhere too
        prune(text.slice(0, query.start) + text.slice(caret), picks());
        closedAt = query.start;
      }
      return;
    }
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      submit();
    } else if (e.key === 'Escape') {
      e.preventDefault();
      dispatch(editing || replyTo ? 'cancel' : 'escape');
    } else if (e.key === 'ArrowUp' && !text) {
      // the last message of mine opens for editing, as in other messengers
      dispatch('editlast', e);
    }
  }
</script>

<form class="composer" class:thread-composer={thread} on:submit|preventDefault={submit}>
  {#if replyTo || editing}
    <div class="draft-ctx" transition:slide={{ duration: 150 }}>
      <Icon name={editing ? 'edit' : 'reply'} size={16} />
      <button type="button" class="grow ctx-body" on:click={() => dispatch('goto', (editing || replyTo).id)}>
        <b>{editing ? $t('chats.editing') : $t('chats.replyingTo', { name: replyName })}</b>
        <span>{preview(editing || replyTo)}</span>
      </button>
      <button type="button" class="icon tiny" title={$t('common.cancel')} aria-label={$t('common.cancel')} on:click={() => dispatch('cancel')}><Icon name="close" size={14} stroke={2.2} /></button>
    </div>
  {/if}
  {#if drawing}
    <Doodle width={480} on:send={sendDoodle} on:close={() => { drawing = false; doodleError = ''; }} />
    {#if doodleError}<p class="error small">{doodleError}</p>{/if}
  {/if}
  {#if polling && !thread && !editing}
    <PollCompose busy={pollBusy} error={pollError} on:send={sendThePoll} on:close={() => { polling = false; pollError = ''; }} />
  {/if}
  {#if rows.length}
    <!-- the field keeps the focus: a press on a row does not take it -->
    <div class="at-list" role="listbox" aria-label={$t('chats.at.list')}>
      {#each rows as row, i (row.id)}
        <button type="button" role="option" aria-selected={i === index} class:on={i === index} on:mousedown|preventDefault={() => pick(row)} on:mouseenter={() => (index = i)}>
          <span class="grow">{row.show}</span>
          <span class="small faint">{row.id === '*' ? $t('chats.at.all') : row.label !== row.show ? row.label : ''}</span>
        </button>
      {/each}
      {#if limitNote}<p class="small error" role="alert">{$t('chats.at.limit')}</p>{/if}
    </div>
  {/if}
  <div class="field" class:withattach={(files || !editing) && !editing}>
    {#if !editing}
      <button type="button" class="attach" title={$t('chats.doodle')} aria-label={$t('chats.doodle')} on:click={() => { drawing = !drawing; doodleError = ''; }}><Icon name="palette" size={18} /></button>
    {/if}
    {#if $isV2 && !thread && !editing}
      <button type="button" class="attach" class:on={polling} title={$t('chats.poll.new')} aria-label={$t('chats.poll.new')} aria-pressed={polling} on:click={() => { polling = !polling; pollError = ''; }}><Icon name="poll" size={18} /></button>
    {/if}
    {#if files && !editing}
      <button type="button" class="attach" title={$t('files.attach')} aria-label={$t('files.attach')} on:click={() => dispatch('attach')}><Icon name="paperclip" size={18} /></button>
    {/if}
    <textarea bind:this={input} class:squeeze rows="1" {placeholder} bind:value={text} on:keydown={keydown} on:input={() => { grow(); track(); typedIn(); }}
      on:keyup={track} on:click={track} on:focus={() => (focused = true)} on:blur={() => (focused = false)} />
    {#if !editing}
      <Menu items={toneItems} align="end" label={$t('chats.tone')} on:select={(e) => (tone = e.detail)}>
        <button slot="trigger" let:toggle let:open type="button" class="attach tone" class:on={!!tone || open}
          title={$t('chats.tone.quick')} aria-label={$t('chats.tone')} aria-pressed={!!tone} on:click={toggle}>
          <Icon name="smile" size={18} />
          {#if tone}<span class="tone-dot" aria-hidden="true"></span>{/if}
        </button>
        <svelte:fragment slot="item" let:it>
          {#if it.tone}
            <span class="tm-name">{it.label}</span>
            <span class="tm-pv" aria-hidden="true"><ToneText tone={it.tone} text="Aa" glyph={false} watch={false} still={tonesStill} /></span>
          {:else}
            <span class="tm-name">{it.label}</span>
          {/if}
          {#if it.hint}<span class="tm-hint">{it.hint}</span>{/if}
        </svelte:fragment>
      </Menu>
    {/if}
    {#if !editing && !text.trim()}
      <VoiceButton replyTo={replyTo ? replyTo.id : ''} threadRoot={thread && $threadStore ? $threadStore.root : ''} disabled={busy} on:sent={() => replyTo && dispatch('cancel')} />
    {:else}
      <button class="send" class:ready={text.trim()} class:kick type="submit" title={$t('chats.send')} aria-label={$t('chats.send')} data-silent disabled={busy || !text.trim()}><Icon name="send" size={17} stroke={2} /></button>
    {/if}
  </div>
</form>

<style>
  .composer { position: relative; }
  .at-list {
    position: absolute; left: 8px; bottom: 100%; z-index: 20; width: min(360px, calc(100% - 16px));
    display: flex; flex-direction: column; padding: 4px; border-radius: 12px;
    background: var(--surface-1); border: 1px solid var(--border); box-shadow: 0 8px 24px rgb(0 0 0 / .25);
  }
  .at-list button { display: flex; align-items: center; gap: 10px; text-align: left; padding: 6px 10px; border-radius: 8px; background: transparent; }
  .at-list button.on { background: var(--accent-soft); }
  .at-list p { padding: 4px 10px; margin: 0; }
  /* the tone button, the one of docs/protocol/v2/tones.md: a dot marks the tone of the next message */
  .attach.tone { position: relative; }
  /* a row of the tone list: its word and a live sample drawn as the message will be */
  .tm-name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .tm-pv { flex: none; min-width: 2.6em; text-align: right; line-height: 1; }
  .tm-hint { font-size: var(--fs-xs); color: var(--faint); }
  .attach.on { color: var(--accent-fg); background: var(--accent-soft); }
  .tone-dot {
    position: absolute; right: 4px; top: 4px; width: 6px; height: 6px;
    border-radius: 50%; background: var(--accent); box-shadow: 0 0 0 2px var(--surface-1);
  }
</style>
