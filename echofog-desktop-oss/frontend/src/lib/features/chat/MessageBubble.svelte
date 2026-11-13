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
  import { encodeDoodle, parseDoodle, doodleIsRef } from '../../doodles.js';
  import { doodleLayers, doodleNextLayer, autoPlayAllowed, reducedMotionPreferred, reduceMotionPref, motionReduced } from '../../stores/feed.js';
  import { parseTone, toneClass } from '../../tones.js';
  import { findGroupLink } from '../../links.js';
  import { useChat, stateOf } from './context.js';

  /** One message of the main history: its quote, text or file, marks, reactions and comments. */
  export let m;
  export let conv;
  export let first = false;
  export let last = false;
  export let q = ''; // the search, to mark in the text
  export let hit = false;
  export let current = false;
  export let flash = false;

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
  $: rootId = doodle ? (doodle.layer === 0 ? m.id : doodle.base) : '';
  $: chain = doodle ? withCurrent(doodleLayers($messages, rootId), m, doodle) : [];
  $: nextLayer = doodle && doodle.layer === 0 ? doodleNextLayer(chain) : 0;
  $: canAdd = !!doodle && doodle.layer === 0 && nextLayer > 0 && (!conv.can || conv.can.send !== false);
  // the tone (docs/protocol/v2/tones.md): a hint for the view, never part of the text. Both reduce
  // motion settings turn the animation off and keep the static look.
  $: tone = !m.deleted ? parseTone(m.meta) : '';
  $: reduced = motionReduced(reducedMotionPreferred(), $reduceMotionPref);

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
  class:hit class:current class:flash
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
  {#if m.deleted}
    <span class="text gone-text"><Icon name="trash" size={13} /> {$t('chats.deletedMsg')}</span>
  {:else if m.withheld}
    <span class="text gone-text">{$t('chats.withheld')}</span>
  {:else if m.file}
    <FileCard file={m.file} mine={m.mine} />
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
    {time(m.ts, $lang)}
    {#if m.mine && conv.kind === 'direct' && !m.deleted}
      {#if m.failed}<span class="st err" title={$t('chats.st.notSent')}>!</span>
      {:else if m.pending}<span class="st" class:relayed={m.state === 'relayed'} title={$t('chats.st.' + stateOf(m))}><Icon name={m.state === 'sent' || m.state === 'relayed' ? 'check' : 'clock'} size={13} stroke={2.4} /></span>
      {:else}<span class="st" title={$t('chats.st.delivered')}><Icon name="checks" size={14} stroke={2.2} /></span>{/if}
    {/if}
  </span>
  {#if !m.deleted && m.reactions.length}
    <div class="reactions">
      {#each m.reactions as r (r.emoji)}
        <button class="rx" class:on={r.mine} disabled={!m.can.react} title={r.by.map((p) => (p === $me.id ? $t('chats.You') : $nameOf(p))).join(', ')}
          on:click|stopPropagation={() => react(m.id, r.emoji, !r.mine)}>{r.emoji}<span>{r.count}</span></button>
      {/each}
    </div>
  {/if}
  {#if !m.deleted && m.replies > 0}
    <button class="replies" on:click|stopPropagation={() => chat.showThread(m)}><Icon name="thread" size={14} /> {$t('chats.comments', { n: m.replies })}</button>
  {/if}
</div>
</div>
{#if m.failed}<div class="fail-note small">{$t('chats.note.notSent')}</div>{:else if m.pending && last}<div class="fail-note small pend">{$t('chats.note.' + stateOf(m))}</div>{/if}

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
</style>
