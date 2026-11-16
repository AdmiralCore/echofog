<script>
  import { onMount, onDestroy } from 'svelte';
  import { App, on } from '../../api.js';
  import { t, tr } from '../../i18n/index.js';
  import { send, chatError } from '../../stores/chats.js';
  import { peerName } from '../../stores/peers.store.js';
  import { motionReduced } from '../../stores/feed.js';
  import { parseDoodle, GRID_W, GRID_H, PALETTE } from '../../doodles.js';
  import Doodle from './Doodle.svelte';
  import { moveMetadata, leaveMetadata, secondsLeft, skipAtMs, slideshow, stripCanvas, PHONE_LIMITS, validWord } from '../../telephone.js';

  /**
   * The card of a broken telephone game (docs/protocol/v2/telephone.md): the start message of a game. The node is the
   * judge: this card asks it for the game as this device resolves it (App.PhoneGame) and draws that. Whoever has the
   * turn sees only the item to build on; everybody sees the chain when the game is over. The hiding is a rule of the
   * game, not a lock, and the card says so.
   */
  export let m;
  export let conv;

  let game = null;
  let failed = false;
  let error = '';
  let word = '';
  let now = Date.now();
  let skew = 0; // the node's clock minus this page's
  let idx = 0;
  let playing = false;
  let saved = false;
  let tick = 0;
  let slideTimer = 0;
  let off = () => {};
  let refreshing = false;
  let again = false;
  let skippedFor = '';

  $: self = game ? game.self : '';
  $: players = game ? game.players : [];
  $: open = game && !game.over ? game.open : null;
  $: mine = !!open && open.player === self;
  $: isPlayer = !!self && players.includes(self);
  $: clock = now + skew;
  $: left = open ? secondsLeft(open, clock) : 0;
  $: lastItem = game && game.chain.length ? game.chain[game.chain.length - 1] : null;
  $: done = game ? game.turns.filter((x) => x.status !== 'open' && x.status !== 'wait').length : 0;
  $: show = game && game.over ? slideshow(game.chain, motionReduced()) : null; // reduced motion: only a press moves on
  $: canSkip = !!open && isPlayer && !mine && clock >= open.openedMs + open.limitMs + PHONE_LIMITS.tolMs;
  $: names = players.map((id) => $peerName(id)).join(', ');

  async function refresh() {
    if (refreshing) { again = true; return; }
    refreshing = true;
    try {
      const g = await App.PhoneGame(conv.ref, m.id);
      skew = g.nowMs - Date.now();
      game = g;
      failed = false;
      if (idx >= g.chain.length) idx = 0;
    } catch (_) {
      if (!game) failed = true; // not a game for this device: the text of the message is shown
    }
    refreshing = false;
    if (again) { again = false; refresh(); }
  }

  async function post(meta) {
    error = '';
    chatError.set('');
    const ok = await send(tr('telephone.fallbackMove'), { threadRoot: m.id, metadata: meta });
    if (!ok) error = tr('telephone.err');
    refresh();
    return ok;
  }

  async function sendDrawing(e) {
    if (!open) return;
    try {
      await post(moveMetadata({ game: m.id, kind: 'draw', n: open.n, prev: open.prev, strokes: e.detail.strokes }));
    } catch (_) { error = tr('telephone.err'); }
  }

  async function sendWord() {
    if (!open || !validWord(word.trim())) return;
    try {
      if (await post(moveMetadata({ game: m.id, kind: 'word', n: open.n, prev: open.prev, word: word.trim() }))) word = '';
    } catch (_) { error = tr('telephone.err'); }
  }

  function skip() {
    if (!open) return;
    skippedFor = open.n + ':' + open.prev;
    return post(moveMetadata({ game: m.id, kind: 'skip', n: open.n, prev: open.prev }));
  }

  const leave = () => post(leaveMetadata(m.id));

  // the starter skips an overrun turn first, the others ten seconds later; the node counts one skip of a turn
  $: if (open && isPlayer && !mine && skippedFor !== open.n + ':' + open.prev && clock >= skipAtMs(open, self === players[0] ? 0 : 1)) skip();

  // the slideshow: a slide at a time, never faster than a second; under reduced motion only by a press
  function go(d) {
    if (!show) return;
    idx = Math.max(0, Math.min(show.slides.length - 1, idx + d));
  }
  function play() {
    if (!show || playing) return;
    playing = true;
    if (idx >= show.slides.length - 1) idx = 0;
    slideTimer = setInterval(() => {
      if (idx >= show.slides.length - 1) { stop(); return; }
      idx += 1;
    }, show.pauseMs);
  }
  function stop() {
    playing = false;
    clearInterval(slideTimer);
  }

  const slideLayers = (s) => (s && s.doodle ? [{ id: s.id, layer: 0, doodle: parseDoodle(JSON.stringify({ doodle: s.doodle })), mine: false }] : []);

  function paintDoodle(ctx, wire, x, y, w, h) {
    const d = parseDoodle(JSON.stringify({ doodle: wire }));
    if (!d) return;
    ctx.fillStyle = '#ffffff';
    ctx.fillRect(x, y, w, h);
    const k = w / GRID_W;
    for (const s of d.strokes) {
      ctx.strokeStyle = s.tool === 'eraser' ? '#ffffff' : PALETTE[s.c] || PALETTE[0];
      ctx.lineWidth = Math.max(1, s.w * k);
      ctx.lineCap = 'round';
      ctx.lineJoin = 'round';
      ctx.beginPath();
      s.points.forEach((p, i) => (i ? ctx.lineTo(x + p.x * k, y + p.y * (h / GRID_H)) : ctx.moveTo(x + p.x * k, y + p.y * (h / GRID_H))));
      ctx.stroke();
    }
  }

  function save() {
    if (!show) return;
    const canvas = stripCanvas(show.slides, paintDoodle, (id) => (id ? $peerName(id) : ''));
    canvas.toBlob((blob) => {
      if (!blob) return;
      const a = document.createElement('a');
      a.href = URL.createObjectURL(blob);
      a.download = 'telephone.png';
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 2000);
      saved = true;
    }, 'image/png');
  }

  onMount(() => {
    refresh();
    tick = setInterval(() => { now = Date.now(); }, 1000);
    off = on('conv:change', (ev) => { if (ev && ev.ref && (!game || !game.over)) refresh(); });
  });
  onDestroy(() => { clearInterval(tick); clearInterval(slideTimer); off(); });
</script>

{#if failed}
  <span class="text">{m.text}</span>
{:else if !game}
  <span class="text faint">{m.text}</span>
{:else}
  <section class="phone" aria-label={$t('telephone.title')}>
    <header>
      <strong>{$t('telephone.title')}</strong>
      <span class="small muted">{$t('telephone.players', { names })}</span>
    </header>

    {#if show}
      <p class="small"><b>{$t('telephone.over')}</b></p>
      {#if show.slides[idx]}
        {@const s = show.slides[idx]}
        <div class="slide" aria-live="polite">
          <p class="small muted">{$t('telephone.slide', { n: idx + 1, total: show.slides.length })} · {$peerName(s.author)}</p>
          {#if s.doodle}
            {#key s.id}<Doodle readonly layers={slideLayers(s)} autoplay={false} width={300} />{/key}
          {:else}
            <p class="word">{s.word}</p>
          {/if}
        </div>
      {/if}
      <div class="acts">
        <button type="button" class="ghost" disabled={idx === 0} on:click={() => { stop(); go(-1); }}>{$t('telephone.back')}</button>
        <button type="button" class="ghost" disabled={idx >= show.slides.length - 1} on:click={() => { stop(); go(1); }}>{$t('telephone.next')}</button>
        <button type="button" class="ghost" on:click={() => (playing ? stop() : play())}>{playing ? $t('telephone.pause') : $t('telephone.play')}</button>
        <button type="button" class="ghost" on:click={save}>{$t('telephone.save')}</button>
      </div>
      {#if saved}<p class="small muted">{$t('telephone.saved')}</p>{/if}
    {:else if open}
      {#if mine}
        {#if open.kind === 'draw'}
          <p class="small"><b>{$t('telephone.toDraw', { word: lastItem ? lastItem.word : '' })}</b></p>
          <Doodle width={300} on:send={sendDrawing} />
        {:else}
          <p class="small"><b>{$t('telephone.toName')}</b></p>
          {#if lastItem && lastItem.doodle}<Doodle readonly layers={slideLayers(lastItem)} autoplay={false} width={300} />{/if}
          <form class="row" on:submit|preventDefault={sendWord}>
            <input type="text" bind:value={word} maxlength="40" placeholder={$t('telephone.wordPlaceholder')} />
            <button type="submit" class="primary" disabled={!validWord(word.trim())}>{$t('telephone.send')}</button>
          </form>
        {/if}
        <p class="small muted">{$t('telephone.secondsLeft', { n: left })}</p>
      {:else}
        <p class="small">{$t('telephone.turnOf', { name: $peerName(open.player) })} · {$t('telephone.secondsLeft', { n: left })}</p>
        <p class="small muted">{$t('telephone.progress', { n: done, total: players.length - 1 })}</p>
        {#if canSkip}<button type="button" class="ghost" on:click={skip}>{$t('telephone.skip')}</button>{/if}
      {/if}
      <p class="small faint">{$t('telephone.hidden')}</p>
      {#if isPlayer && self !== players[0]}<button type="button" class="link small" on:click={leave}>{$t('telephone.leave')}</button>{/if}
    {/if}
    {#if error}<p class="small error">{error}</p>{/if}
  </section>
{/if}

<style>
  .phone { display: flex; flex-direction: column; gap: 6px; max-width: 320px; padding: 8px 10px; border-radius: 12px; background: var(--surface-2, rgba(127, 127, 127, 0.1)); }
  header { display: flex; flex-direction: column; gap: 2px; }
  .word { font-size: 22px; font-weight: 600; text-align: center; padding: 18px 8px; overflow-wrap: anywhere; }
  .acts, .row { display: flex; gap: 6px; flex-wrap: wrap; align-items: center; }
  .row input { flex: 1; min-width: 0; }
  .link { background: none; border: 0; padding: 0; color: var(--muted); text-decoration: underline; cursor: pointer; align-self: flex-start; }
</style>
