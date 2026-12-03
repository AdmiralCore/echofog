<script>
  import { react, preview, messages, send } from '../../stores/chats.js';
  import { savedIds } from '../../stores/saved.js';
  import { me } from '../../stores/session.js';
  import { time } from '../../format.js';
  import { linkify, mark, linkHost } from '../../linkify.js';
  import { t, lang, tr } from '../../i18n/index.js';
  import Icon from '../../components/ui/Icon.svelte';
  import Avatar from '../../components/ui/Avatar.svelte';
  import FileCard from '../../components/FileCard.svelte';
  import InviteCard from './InviteCard.svelte';
  import Doodle from './Doodle.svelte';
  import PhoneCard from './PhoneCard.svelte';
  import { parsePhone } from '../../telephone.js';
  import { encodeDoodle, parseDoodle, doodleIsRef } from '../../doodles.js';
  import { doodleLayers, doodleNextLayer, autoPlayAllowed, reducedMotionPreferred, reduceMotionPref, motionReduced, pastBurstKey, liveBurst, markBurstSeen } from '../../stores/feed.js';
  import { parseTone, toneClass } from '../../tones.js';
  import { parseForward } from '../../forward.js';
  import { findGroupLink } from '../../links.js';
  import { useChat, stateOf } from './context.js';
  import { onDestroy, onMount } from 'svelte';
  import { reduced as motionOff, pop, DUR } from '../../motion.js';

  /** One message of the main history: its quote, text or file, marks, reactions and comments. */
  export let m;
  export let conv;
  export let first = false;
  export let last = false;
  export let q = ''; // the search, to mark in the text
  export let hit = false;
  export let current = false;
  export let flash = false;
  // how the message comes in (MessageList decides: only a new one moves) and the settling of a deleted one
  export let enter = null;
  export let collapsing = false;

  // the entrance is read once, when the bubble is made: a bubble drawn from history has none, and a bubble that
  // had one drops it when it ends, so nothing keeps will-change on
  const enterKind = enter ? enter.kind : '';
  const enterDelay = enter && enter.delay ? enter.delay : 0;
  let entering = !!enter;
  function entered(e) {
    if (e.target === e.currentTarget) entering = false;
  }

  // delivery: a new mark fades in and pops once; a failure shakes (chat.css). Nothing on the first look.
  let stShown = null;
  let stSwap = false;
  let stShake = false;
  let stTimer = 0;
  $: stKey = m.failed ? 'failed' : m.pending ? 'p:' + m.state : 'done';
  $: stChanged(stKey);
  function stChanged(k) {
    if (stShown === null) { stShown = k; return; }
    if (k === stShown) return;
    stShown = k;
    if ($motionOff) return;
    clearTimeout(stTimer);
    stShake = k === 'failed';
    stSwap = !stShake;
    stTimer = setTimeout(() => { stSwap = false; stShake = false; }, DUR('--dur-slow'));
  }

  // reactions: the count turns only once the bubble is on screen (flipCls is read when the number is made, not
  // when `live` changes), and an own reaction flashes once
  let live = false;
  const flipCls = () => (live ? 'flip' : '');
  let flashEmoji = '';
  let flashTimer = 0;
  onMount(() => { const id = setTimeout(() => { live = true; }, 300); return () => clearTimeout(id); });
  function pressed(r) {
    if (!r.mine && !$motionOff) {
      flashEmoji = r.emoji;
      clearTimeout(flashTimer);
      flashTimer = setTimeout(() => { flashEmoji = ''; }, DUR('--dur-slow'));
    }
    react(m.id, r.emoji, !r.mine);
  }
  onDestroy(() => { clearTimeout(stTimer); clearTimeout(flashTimer); });

  const chat = useChat();
  const { nameOf, quoteOf, authorName } = chat;
  $: who = m.mine ? $me.id : conv.kind === 'group' ? m.sender : conv.peerId || conv.id;
  $: isSaved = $savedIds.has(conv.id + '/' + m.id);
  $: quoted = m.replyTo && !m.deleted ? $quoteOf(m.replyTo) : null;
  $: groupLink = !m.deleted && !m.file ? findGroupLink(m.text) : '';
  // a drawing (docs/protocol/v2/doodles.md): the original (layer 0) shows the whole chain of
  // layers; an edit itself is a compact line that leads back to the original
  let doodleOpen = false;
  let doodleError = '';
  let doodleView;
  $: doodle = !m.deleted && m.meta ? parseDoodle(m.meta) : null;
  $: phone = !m.deleted && m.meta && m.meta.includes('"phone"') ? parsePhone(m.meta) : null; // the start of a telephone game
  $: rootId = doodle ? (doodle.layer === 0 ? m.id : doodle.base) : '';
  $: chain = doodle ? withCurrent(doodleLayers($messages, rootId), m, doodle) : [];
  $: nextLayer = doodle && doodle.layer === 0 ? doodleNextLayer(chain) : 0;
  $: canAdd = !!doodle && doodle.layer === 0 && nextLayer > 0 && (!conv.can || conv.can.send !== false);
  // the tone (docs/protocol/v2/tones.md): a hint for the view, never part of the text. Both reduce
  // motion settings turn the animation off and keep the static look.
  $: tone = !m.deleted ? parseTone(m.meta) : '';
  // "forwarded from" (docs/protocol/v2/forward.md): what the sender states, shown above the message
  $: forwardedFrom = !m.deleted ? parseForward(m.meta) : '';
  $: reduced = motionReduced(reducedMotionPreferred(), $reduceMotionPref);

  // a combo (docs/protocol/v2/combos.md): five people with one reaction inside a minute. The
  // key is deterministic, so the device shows each burst once; the static variant stays under
  // either reduce-motion setting. Only a burst that forms while the message is on screen plays:
  // the combo the loaded history already carries when the bubble appears is the past, so opening
  // a long chat neither bursts a storm nor marks unseen bursts as shown.
  let burst = null;
  let burstTimer = null;
  const pastKey = pastBurstKey(m);
  $: if (m.deleted) hideCombo(); else showCombo(m);
  function showCombo(msg) {
    const b = liveBurst(msg, pastKey);
    if (!b || !markBurstSeen(b.key)) return;
    burst = b;
    if (burstTimer) clearTimeout(burstTimer);
    burstTimer = setTimeout(() => { burst = null; burstTimer = null; }, 1800);
  }
  function hideCombo() {
    if (burstTimer) clearTimeout(burstTimer);
    burstTimer = null;
    burst = null;
  }
  onDestroy(() => { if (burstTimer) clearTimeout(burstTimer); });

  // the open history normally holds the root; a thread panel or a half-loaded page may not
  function withCurrent(list, msg, d) {
    if (list.some((l) => l.id === msg.id)) return list;
    const next = [...list, { id: msg.id, layer: d.layer, doodle: d, mine: msg.mine }];
    next.sort((a, b) => a.layer - b.layer || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
    return next;
  }

  async function sendLayer(e) {
    doodleError = '';
    let meta;
    try {
      meta = encodeDoodle({ base: rootId, layer: nextLayer, strokes: e.detail.strokes });
    } catch (_) {
      doodleError = tr('chats.doodleTooBig');
      return;
    }
    const sent = await send(tr('chats.doodleFallback'), { metadata: meta });
    if (sent) doodleOpen = false;
    else doodleError = tr('chats.doodleFailed');
  }
</script>

<div class="mrow" class:mine={m.mine} class:first class:last class:grp={conv.kind === 'group'}>
<div class="av-col">
  {#if first}<span class="av-pic f"><Avatar id={who} name={$authorName(m)} src={m.mine ? '' : conv.kind === 'direct' ? conv.avatar || '' : ''} size={32} /></span>{/if}
  {#if last}<span class="av-pic l"><Avatar id={who} name={$authorName(m)} src={m.mine ? '' : conv.kind === 'direct' ? conv.avatar || '' : ''} size={32} /></span>{/if}
</div>
<!-- svelte-ignore a11y-no-static-element-interactions -->
<div class="msg" data-mid={m.id} class:mine={m.mine} class:pending={m.pending} class:failed={m.failed} class:first class:last class:gone={m.deleted}
  class:hit class:current class:flash class:collapsing
  class:enter-in={entering && enterKind === 'in'} class:enter-send={entering && enterKind === 'send'} class:enter-fade={entering && enterKind === 'fade'}
  style={enterDelay ? `--enter-delay:${enterDelay}ms` : null} on:animationend={entered}
  on:contextmenu={(e) => chat.openMenu(e, m)} on:dblclick={() => m.can.reply && !m.deleted && chat.startReply(m)}>
  {#if first}<div class="sender">{$authorName(m)}</div>{/if}
  <button class="more" title={$t('chats.msgActions')} aria-label={$t('chats.msgActions')} on:click={(e) => chat.openMenu(e, m)}><Icon name="chevronDown" size={15} /></button>
  {#if m.replyTo && !m.deleted}
    <button class="quote" on:click|stopPropagation={() => chat.goTo(m.replyTo)} disabled={!quoted}>
      {#if quoted}
        <b>{$authorName(quoted)}</b>
        <span>{preview(quoted)}</span>
      {:else}
        <span class="faint">{$t('chats.quoteUnavailable')}</span>
      {/if}
    </button>
  {/if}
  {#if forwardedFrom}<div class="fwd small faint"><Icon name="reply" size={12} /> {$t('chats.forwardedFrom', { name: forwardedFrom })}</div>{/if}
  {#if m.deleted}
    <span class="text gone-text"><Icon name="trash" size={13} /> {$t('chats.deletedMsg')}</span>
  {:else if m.withheld}
    <span class="text gone-text">{$t('chats.withheld')}</span>
  {:else if m.file}
    <FileCard file={m.file} mine={m.mine} />
  {:else if phone && phone.k === 'start'}
    <PhoneCard {m} {conv} />
  {:else if doodle}
    {#if doodle.layer === 0}
      {#if doodleIsRef(doodle)}
        <p class="text doodle-ref"><Icon name="paperclip" size={13} /> {$t('chats.doodleRef')}</p>
      {:else}
        <div class="doodle-msg">
        <Doodle readonly layers={chain} autoplay={autoPlayAllowed(reducedMotionPreferred(), $reduceMotionPref)} bind:this={doodleView} width={320} />
        <div class="doodle-acts">
          <button type="button" class="doodle-act" title={$t('chats.doodlePlay')} on:click|stopPropagation={() => doodleView?.play()}>
            <Icon name="play" size={12} /> {$t('chats.doodlePlay')}
          </button>
          {#if canAdd}
            <button type="button" class="doodle-act" title={$t('chats.doodleAdd')} on:click|stopPropagation={() => { doodleOpen = !doodleOpen; doodleError = ''; }}>
              <Icon name="edit" size={12} /> {$t('chats.doodleAdd')}
            </button>
          {/if}
        </div>
        {#if doodleOpen}
          <Doodle width={320} base={rootId} layer={nextLayer} below={chain} on:send={sendLayer} on:close={() => { doodleOpen = false; doodleError = ''; }} />
        {/if}
        {#if doodleError}<p class="small doodle-err">{doodleError}</p>{/if}
        </div>
      {/if}
    {:else}
      <button type="button" class="doodle-layer" on:click|stopPropagation={() => chat.goTo(rootId)}>
        <Icon name="palette" size={13} /> {$t('chats.doodleLayer', { n: doodle.layer })}
      </button>
    {/if}
  {:else}
    <span class="text {toneClass(tone, reduced)}" data-tone={tone || null}>{#each mark(linkify(m.text), q) as p}{#if p.href}<a href={p.href} title={linkHost(p.href)} rel="noreferrer noopener" on:click={(e) => chat.openLink(e, p.href)}>{#if p.mark}<mark>{p.text}</mark>{:else}{p.text}{/if}</a>{:else if p.mark}<mark>{p.text}</mark>{:else}{p.text}{/if}{/each}{#if tone === 'love'}<span class="tone-hearts" class:anim={!reduced} aria-hidden="true">♥</span>{/if}</span>
    {#if groupLink}<InviteCard link={groupLink} mine={m.mine} />{/if}
  {/if}
  <span class="meta">
    {#if m.pinned}<span class="saved-mark" title={$t('chats.pinned')}><Icon name="pin" size={11} stroke={2.4} /></span>{/if}
    {#if isSaved}<span class="saved-mark" title={$t('saved.saved')}><Icon name="bookmark" size={11} stroke={2.4} /></span>{/if}
    {#if m.edited && !m.deleted}<span class="edited" title={chat.fullTime(m.editedAt)}>{$t('chats.edited')}</span>{/if}
    <span class="mtime">{time(m.ts, $lang)}</span>
    {#if m.mine && conv.kind === 'direct' && !m.deleted}
      {#if m.failed}<span class="st err" class:shake={stShake} title={$t('chats.st.notSent')}>!</span>
      {:else if m.pending}<span class="st" class:swap={stSwap} class:relayed={m.state === 'relayed'} title={$t('chats.st.' + stateOf(m))}><Icon name={m.state === 'sent' || m.state === 'relayed' ? 'check' : 'clock'} size={13} stroke={2.4} /></span>
      {:else}<span class="st" class:swap={stSwap} title={$t('chats.st.delivered')}><Icon name="checks" size={14} stroke={2.2} /></span>{/if}
    {/if}
  </span>
  {#if !m.deleted && m.reactions.length}
    <div class="reactions">
      {#each m.reactions as r (r.emoji)}
        <button class="rx" class:on={r.mine} class:flash={flashEmoji === r.emoji} in:pop|local={{ spring: true }} disabled={!m.can.react} title={r.by.map((p) => (p === $me.id ? $t('chats.You') : $nameOf(p))).join(', ')}
          on:click|stopPropagation={() => pressed(r)}>{r.emoji}{#key r.count}<span class="cnt {flipCls()}">{r.count}</span>{/key}</button>
      {/each}
    </div>
  {/if}
  {#if !m.deleted && m.replies > 0}
    <button class="replies" on:click|stopPropagation={() => chat.showThread(m)}><Icon name="thread" size={14} /> {$t('chats.comments', { n: m.replies })}</button>
  {/if}
</div>
</div>
{#if m.failed}<div class="fail-note small">{$t('chats.note.notSent')}</div>{:else if m.pending && last}<div class="fail-note small pend">{$t('chats.note.' + stateOf(m))}</div>{/if}

{#if burst}
  <!-- a burst sits over the chat, not in the feed: no layout, no scroll and no press is touched -->
  <div class="combo-burst" class:still={reduced} role="status" aria-label={$t('chats.comboBurst', { emoji: burst.emoji, n: burst.by.length })}>
    <span class="combo-emoji" aria-hidden="true">{burst.emoji}</span>
    <span class="combo-label">{$t('chats.combo')} ×{burst.by.length}</span>
  </div>
{/if}

<style>
  .doodle-msg { max-width: 320px; }
  .doodle-acts { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 2px; }
  .doodle-act {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 6px;
    border: 1px solid var(--border);
    border-radius: var(--r-sm);
    background: transparent;
    color: var(--muted);
    font-size: 12px;
    cursor: pointer;
  }
  .doodle-act:hover { color: var(--accent-fg); border-color: var(--accent); }
  .doodle-layer {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 6px;
    border: 1px dashed var(--border);
    border-radius: var(--r-sm);
    background: transparent;
    color: var(--muted);
    font-size: 12px;
    cursor: pointer;
  }
  .doodle-err { margin: 4px 0 0; color: var(--danger, #e5484d); }
  .doodle-ref { display: inline-flex; align-items: center; gap: 6px; }

  /* ---- tones (docs/protocol/v2/tones.md) ---------------------------------------------------- */
  /* the static look always; the animation only when motion is allowed (.anim, not .still) */
  .fwd { display: flex; align-items: center; gap: 4px; margin-bottom: 2px; font-style: italic; overflow-wrap: anywhere; }
  .text.tone { display: inline-block; max-width: 100%; }
  .text.tone-whisper { font-size: .86em; opacity: .6; }
  .text.tone-shout { font-size: 1.24em; font-weight: 700; line-height: 1.3; }
  .text.tone-cry { color: #4f86c6; }
  .text.tone-sad { color: var(--muted); transform: translateY(2px); }
  .text.tone-scared { color: color-mix(in srgb, var(--text) 55%, var(--surface-1)); }
  .text.tone-joy { color: #b9791c; }
  .text.tone-sarcasm { font-style: italic; transform: rotate(-1deg); }
  .text.tone-love { color: #cf4a83; }
  .text.tone-mystic { letter-spacing: .07em; text-shadow: 0 0 12px color-mix(in srgb, var(--accent-fg) 60%, transparent); }

  .text.tone-whisper.anim { animation: tone-whisper 3.2s ease-in-out infinite; }
  @keyframes tone-whisper {
    0%, 100% { opacity: .32; }
    45% { opacity: .8; }
  }
  .text.tone-shout.anim { animation: tone-shout .38s ease-in-out infinite; }
  @keyframes tone-shout {
    0%, 100% { transform: translateX(0); }
    20% { transform: translateX(-1.2px) rotate(-.3deg); }
    40% { transform: translateX(1.2px) rotate(.3deg); }
    60% { transform: translateX(-.8px); }
    80% { transform: translateX(.8px); }
  }
  .text.tone-cry.anim { animation: tone-cry 3s ease-in-out infinite; }
  @keyframes tone-cry {
    /* a drop runs down the letters themselves; the block does not move */
    0%, 40%, 100% { text-shadow: 0 0 0 rgba(79, 134, 198, 0); }
    58% { text-shadow: 0 1px 0 rgba(79, 134, 198, .45); }
    74% { text-shadow: 0 3px 1px rgba(79, 134, 198, .6); }
    90% { text-shadow: 0 6px 2px rgba(79, 134, 198, 0); }
  }
  .text.tone-sad.anim { animation: tone-sad 4.2s ease-in-out infinite; }
  @keyframes tone-sad {
    0%, 100% { transform: translateY(1px); opacity: 1; }
    50% { transform: translateY(3px); opacity: .82; }
  }
  .text.tone-scared.anim { animation: tone-scared .18s linear infinite; }
  @keyframes tone-scared {
    0%, 100% { transform: translate(0, 0); }
    25% { transform: translate(-.7px, .7px); }
    50% { transform: translate(.7px, -.4px); }
    75% { transform: translate(-.4px, -.7px); }
  }
  .text.tone-joy.anim { animation: tone-joy 1.5s ease-in-out infinite; }
  @keyframes tone-joy {
    0%, 100% { transform: translateY(0); }
    40% { transform: translateY(-3px); }
    60% { transform: translateY(-1px); }
  }
  .text.tone-sarcasm.anim { animation: tone-sarcasm 4.5s ease-in-out infinite; }
  @keyframes tone-sarcasm {
    0%, 100% { transform: rotate(-1.2deg) skewX(-1deg); }
    50% { transform: rotate(1deg) skewX(1deg); }
  }
  .text.tone-love.anim { animation: tone-love 2.6s ease-in-out infinite; }
  @keyframes tone-love {
    0%, 100% { transform: translateY(0); }
    50% { transform: translateY(-1.5px); }
  }
  .tone-hearts { display: inline-block; margin-left: .25em; font-size: .9em; color: #cf4a83; }
  .tone-hearts.anim { animation: tone-heart 2.6s ease-out infinite; }
  @keyframes tone-heart {
    0% { transform: translateY(1px); opacity: .2; }
    35% { opacity: 1; }
    100% { transform: translateY(-9px); opacity: 0; }
  }
  .text.tone-mystic.anim { animation: tone-mystic 5s ease-in-out infinite; }
  @keyframes tone-mystic {
    0%, 100% { text-shadow: 0 0 6px rgba(114, 211, 193, .25); }
    50% { text-shadow: 0 0 14px rgba(114, 211, 193, .7); }
  }

  /* the user's switch from MSG-FUN-1 and the system setting: no animation, the look stays */
  .text.tone.still { animation: none !important; }
  @media (prefers-reduced-motion: reduce) {
    .text.tone.anim, .tone-hearts.anim { animation: none !important; }
  }

  /* ---- combos (docs/protocol/v2/combos.md) -------------------------------------------------- */
  /* over the chat, never in its flow: the feed keeps its height and the scroll its place */
  .combo-burst {
    position: absolute; inset: 0; z-index: 15; pointer-events: none;
    display: flex; flex-direction: column; align-items: center; justify-content: center;
    gap: 8px; overflow: hidden;
  }
  .combo-emoji {
    font-size: clamp(48px, 12vw, 120px); line-height: 1;
    filter: drop-shadow(0 6px 18px rgba(0, 0, 0, .25));
    animation: combo-pop 1.8s ease-out both;
  }
  .combo-label {
    padding: 3px 12px; border-radius: 999px;
    background: var(--surface-3); color: var(--text);
    font-size: var(--fs-sm); font-weight: var(--fw-semibold);
    animation: combo-label 1.8s ease-out both;
  }
  @keyframes combo-pop {
    0% { transform: scale(.35); opacity: 0; }
    18% { transform: scale(1.15); opacity: 1; }
    42% { transform: scale(1); opacity: 1; }
    100% { transform: scale(1.45) translateY(-20px); opacity: 0; }
  }
  @keyframes combo-label {
    0%, 55% { opacity: 0; transform: translateY(6px); }
    65%, 90% { opacity: 1; transform: none; }
    100% { opacity: 0; }
  }
  /* either reduce-motion setting keeps the static variant: the emoji and the count, still */
  .combo-burst.still .combo-emoji,
  .combo-burst.still .combo-label { animation: none; }
  @media (prefers-reduced-motion: reduce) {
    .combo-emoji, .combo-label { animation: none !important; }
  }
</style>
