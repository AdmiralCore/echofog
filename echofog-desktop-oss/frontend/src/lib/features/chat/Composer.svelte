<script>
  import { createEventDispatcher, tick } from 'svelte';
  import { slide } from 'svelte/transition';
  import { preview, send, thread as threadStore } from '../../stores/chats.js';
  import { t, tr } from '../../i18n/index.js';
  import Icon from '../../components/ui/Icon.svelte';
  import Menu from '../../components/ui/Menu.svelte';
  import Doodle from './Doodle.svelte';
  import { encodeDoodle } from '../../doodles.js';
  import { TONES, drawingCaption, outgoing, toneMetadata, withTone } from '../../tones.js';
  import { toneGlyph, toneLabelKey } from '../../toneregistry.js';
  import ToneText from '../../components/ToneText.svelte';
  import { motionReduced, reducedMotionPreferred, reduceMotionPref } from '../../stores/feed.js';
  import { reduced, wow, DUR } from '../../motion.js';

  /** Where a message or a comment is written: the text, the answer or edit under way, a file. */
  export let text = '';
  export let replyTo = null; // the message answered
  export let editing = null; // my message whose text is changing
  export let replyName = ''; // who is answered
  export let placeholder = '';
  export let files = false; // offer to attach a file
  export let thread = false; // the composer of a thread panel
  export let busy = false;

  const dispatch = createEventDispatcher();
  let input;
  let drawing = false;
  let doodleError = '';
  let tone = ''; // the tone of the next message ('' ordinary), docs/protocol/v2/tones.md

  $: if (editing) drawing = false;
  $: if (editing) tone = '';
  // two presses: the tone button opens this list, a pick chooses one
  $: toneItems = [
    { id: '', label: $t('chats.tone.none'), icon: 'message' },
    { separator: true },
    ...TONES.map((name) => ({ id: name, tone: name, label: $t(toneLabelKey(name)), hint: name === tone ? '✓' : '' })),
  ];

  $: tonesStill = $reduced || motionReduced(reducedMotionPreferred(), $reduceMotionPref); // the previews in the list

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
    const sent = await send(caption, {
      replyTo: replyTo ? replyTo.id : '',
      threadRoot: thread && $threadStore ? $threadStore.root : '',
      metadata: picked ? withTone(meta, picked) : meta,
    });
    if (sent) {
      drawing = false;
      text = '';
      tone = '';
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
    dispatch('submit', { text: next.text, metadata: next.tone ? toneMetadata(next.tone) : '' });
    // the tone stays until the chat says the message is sent: a failed send keeps it for another try
  }

  function keydown(e) {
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
  <div class="field" class:withattach={(files || !editing) && !editing}>
    {#if !editing}
      <button type="button" class="attach" title={$t('chats.doodle')} aria-label={$t('chats.doodle')} on:click={() => { drawing = !drawing; doodleError = ''; }}><Icon name="palette" size={18} /></button>
    {/if}
    {#if files && !editing}
      <button type="button" class="attach" title={$t('files.attach')} aria-label={$t('files.attach')} on:click={() => dispatch('attach')}><Icon name="paperclip" size={18} /></button>
    {/if}
    <textarea bind:this={input} class:squeeze rows="1" {placeholder} bind:value={text} on:keydown={keydown} on:input={grow} />
    {#if !editing}
      <Menu items={toneItems} align="end" label={$t('chats.tone')} on:select={(e) => (tone = e.detail)}>
        <button slot="trigger" let:toggle let:open type="button" class="attach tone" class:on={!!tone || open}
          title={$t('chats.tone.quick')} aria-label={$t('chats.tone')} aria-pressed={!!tone} on:click={toggle}>
          <Icon name="smile" size={18} />
          {#if tone}<span class="tone-dot" aria-hidden="true"></span>{/if}
        </button>
        <svelte:fragment slot="item" let:it>
          {#if it.tone}
            <span class="tm-glyph" aria-hidden="true">{@html toneGlyph(it.tone)}</span>
            <span class="tm-name">{it.label}</span>
            <span class="tm-pv" aria-hidden="true"><ToneText tone={it.tone} text="Aa" glyph={false} watch={false} still={tonesStill} /></span>
          {:else}
            <span class="tm-name">{it.label}</span>
          {/if}
          {#if it.hint}<span class="tm-hint">{it.hint}</span>{/if}
        </svelte:fragment>
      </Menu>
    {/if}
    <button class="send" class:ready={text.trim()} class:kick type="submit" title={$t('chats.send')} aria-label={$t('chats.send')} data-silent disabled={busy || !text.trim()}><Icon name="send" size={17} stroke={2} /></button>
  </div>
</form>

<style>
  /* the tone button, the one of docs/protocol/v2/tones.md: a dot marks the tone of the next message */
  .attach.tone { position: relative; }
  /* a row of the tone list: its glyph, its word and a live sample drawn as the message will be */
  .tm-glyph { display: inline-flex; width: 16px; height: 16px; flex: none; }
  .tm-glyph :global(svg) { width: 100%; height: 100%; }
  .tm-name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .tm-pv { flex: none; min-width: 2.6em; text-align: right; line-height: 1; }
  .tm-hint { font-size: var(--fs-xs); color: var(--faint); }
  .attach.on { color: var(--accent-fg); background: var(--accent-soft); }
  .tone-dot {
    position: absolute; right: 4px; top: 4px; width: 6px; height: 6px;
    border-radius: 50%; background: var(--accent); box-shadow: 0 0 0 2px var(--surface-1);
  }
</style>
