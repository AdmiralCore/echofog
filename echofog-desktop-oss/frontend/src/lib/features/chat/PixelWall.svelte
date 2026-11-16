<script>
  import { createEventDispatcher, onMount, onDestroy } from 'svelte';
  import { App, errText, on } from '../../api.js';
  import { t } from '../../i18n/index.js';
  import Modal from '../../components/ui/Modal.svelte';
  import {
    PALETTE, EMPTY, LIMITS, PLAY_TICK_MS, cellsOf, gridAt, nextFrame, waitLeft, clock, cellFromPoint, cellSize, settingsOf,
    timelapseAutoplay, pendingOf, limitOf, PENDING_ALPHA,
  } from '../../stores/pixelwall.js';
  import { motionReduced } from '../../stores/feed.js';

  /**
   * The pixel wall of a space (docs/protocol/v2/pixelwall.md): one canvas for the whole group, one pixel per
   * interval per member. The node decides what counts; this view draws what it says, places a pixel on a click
   * and plays the history back. Nothing here sends more than a placed pixel or the settings.
   */
  export let conv;

  const dispatch = createEventDispatcher();
  const BOX = 512; // the largest side of the canvas on the screen, in pixels

  let wall = null;
  let error = '';
  let note = '';
  let canvas;
  let color = 5;
  let cursor = { x: 0, y: 0 };
  let now = Date.now();
  let frames = null; // the timelapse, loaded when it is looked at
  let k = 0; // frames shown while scrubbing; total means "now"
  let scrubbing = false;
  let playing = false;
  let timer = 0;
  let tick = 0;
  let refreshing = false;
  let again = false;
  let off = () => {};
  let side = LIMITS.defaultSide;
  let minutes = LIMITS.defaultInterval / 60;
  let enabled = true;
  let settingsFor = '';
  let members = [];
  let victim = '';

  $: w = wall ? wall.width : 0;
  $: h = wall ? wall.height : 0;
  $: cells = wall ? cellsOf(wall) : new Uint8Array(0);
  $: total = frames ? frames.length : (wall ? wall.counted : 0);
  $: left = wall ? waitLeft(wall.nextAt, now) : 0;
  $: reduced = motionReduced();
  $: shown = scrubbing && frames ? gridAt(w, h, frames, k) : cells;
  $: pend = wall ? pendingOf(wall) : new Uint8Array(0);
  $: limit = limitOf(wall);
  $: if (canvas && wall) draw(shown, w, h, cursor, pend);
  $: if (wall && wall.canClear && !wall.closed && !members.length) loadMembers();
  $: if (wall && wall.canSetup && settingsFor !== conv.groupId + ':' + wall.width + 'x' + wall.height + ':' + wall.intervalSecs + ':' + wall.enabled) {
    settingsFor = conv.groupId + ':' + wall.width + 'x' + wall.height + ':' + wall.intervalSecs + ':' + wall.enabled;
    if (wall.configured) { side = wall.width; minutes = wall.intervalSecs / 60; enabled = wall.enabled; }
  }

  function css(name, fallback) {
    try {
      return getComputedStyle(canvas).getPropertyValue(name).trim() || fallback;
    } catch (_) {
      return fallback;
    }
  }

  function draw(grid, cw, ch, cur, pd) {
    if (!canvas || !cw || !ch) return;
    const s = cellSize(cw, ch, BOX);
    canvas.width = cw * s;
    canvas.height = ch * s;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    ctx.fillStyle = css('--surface-1', '#f0f0f0');
    ctx.fillRect(0, 0, canvas.width, canvas.height);
    for (let y = 0; y < ch; y++) {
      for (let x = 0; x < cw; x++) {
        const v = grid[y * cw + x];
        if (v === undefined || v === EMPTY || v >= PALETTE.length) continue;
        // a pixel nobody has confirmed yet is drawn half transparent (not while the history is scrubbed)
        ctx.globalAlpha = !scrubbing && pd[y * cw + x] === 1 ? PENDING_ALPHA : 1;
        ctx.fillStyle = PALETTE[v];
        ctx.fillRect(x * s, y * s, s, s);
      }
    }
    ctx.globalAlpha = 1;
    if (!scrubbing && wall && wall.canPlace) {
      ctx.strokeStyle = css('--accent', '#0083C7');
      ctx.lineWidth = Math.max(1, Math.min(2, s / 2));
      ctx.strokeRect(cur.x * s + 0.5, cur.y * s + 0.5, s - 1, s - 1);
    }
  }

  async function load() {
    if (refreshing) { again = true; return; }
    refreshing = true;
    try {
      const wl = await App.PixelWall(conv.groupId);
      wall = wl;
      error = '';
      if (frames && !scrubbing) frames = null; // the history changed: it is read again when looked at
    } catch (err) {
      error = errText(err);
    } finally {
      refreshing = false;
      if (again) { again = false; setTimeout(load, 350); }
    }
  }

  async function loadFrames() {
    if (frames) return;
    const out = [];
    let got = 0;
    for (let guard = 0; guard < 200; guard++) {
      const page = await App.PixelHistory(conv.groupId, got, 5000);
      for (const f of page.frames || []) out.push({ x: f.x, y: f.y, c: f.c });
      got += (page.frames || []).length;
      if (!(page.frames || []).length || got >= page.total) break;
    }
    frames = out;
  }

  async function place(x, y) {
    if (!wall || !wall.canPlace || left > 0 || scrubbing) return;
    note = '';
    try {
      await App.PixelPlace(conv.groupId, x, y, color);
      await load();
    } catch (err) {
      error = errText(err);
      await load();
    }
  }

  function click(e) {
    const c = cellFromPoint(e.clientX, e.clientY, canvas.getBoundingClientRect(), w, h);
    if (!c) return;
    cursor = c;
    place(c.x, c.y);
  }

  function key(e) {
    if (!wall) return;
    const d = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[e.key];
    if (d) {
      e.preventDefault();
      cursor = { x: Math.max(0, Math.min(w - 1, cursor.x + d[0])), y: Math.max(0, Math.min(h - 1, cursor.y + d[1])) };
    } else if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      place(cursor.x, cursor.y);
    }
  }

  async function startScrub() {
    try { await loadFrames(); } catch (err) { error = errText(err); return; }
    scrubbing = true;
  }

  async function scrub(e) {
    const v = Number(e.target.value); // read before the history is loaded: the field is redrawn meanwhile
    await startScrub();
    k = Math.min(total, Math.max(0, v));
    if (k >= total) scrubbing = false;
  }

  async function play() {
    if (playing) { stop(); return; }
    await startScrub();
    if (!frames || !frames.length) return;
    if (k >= frames.length) k = 0;
    scrubbing = true;
    playing = true;
    // at most three redraws a second: nothing flashes
    timer = setInterval(() => {
      k = nextFrame(k, frames.length);
      if (k >= frames.length) stop(true);
    }, PLAY_TICK_MS);
  }

  function stop(done = false) {
    clearInterval(timer);
    timer = 0;
    playing = false;
    if (done) scrubbing = false;
  }

  async function save() {
    note = '';
    try {
      const path = await App.PixelExport(conv.groupId, conv.name || 'wall', Math.max(1, Math.min(16, Math.floor(1024 / Math.max(w, h, 1)))));
      if (path) note = $t('chats.wall.saved');
    } catch (err) {
      error = errText(err);
    }
  }

  async function loadMembers() {
    try {
      members = ((await App.ListGroupMembers(conv.groupId)) || []).filter((m) => !m.isMe);
      if (!victim && members.length) victim = members[0].peerId;
    } catch (err) {
      error = errText(err);
    }
  }

  async function clearAuthor() {
    if (!victim) return;
    error = '';
    note = '';
    try {
      await App.PixelClear(conv.groupId, victim);
      note = $t('chats.wall.cleared');
      frames = null;
      await load();
    } catch (err) {
      error = errText(err);
    }
  }

  async function apply() {
    const s = settingsOf({ side, minutes, enabled });
    if (!s) { error = $t('chats.wall.badSettings'); return; }
    error = '';
    try {
      await App.PixelSetup(conv.groupId, s.enabled, s.width, s.height, s.intervalSecs);
      note = $t('chats.wall.applied');
      await load();
    } catch (err) {
      error = errText(err);
    }
  }

  onMount(() => {
    load();
    tick = setInterval(() => { now = Date.now(); }, 1000);
    off = on('group:event', (ev) => {
      if (ev && ev.kind === 'pixel' && (ev.groupId === conv.groupId || ev.groupID === conv.groupId)) load();
    });
  });
  onDestroy(() => {
    clearInterval(timer);
    clearInterval(tick);
    off();
  });
</script>

<Modal width={620} label={$t('chats.wall.title')} on:close={() => dispatch('close')}>
  <div class="wall">
    <div class="head">
      <h3>{$t('chats.wall.title')}</h3>
      {#if wall && wall.configured}<span class="small muted">{$t('chats.wall.counted', { n: wall.counted })}</span>{/if}
    </div>
    <p class="small muted">{$t('chats.wall.hint')}</p>

    {#if !wall && !error}
      <p class="small muted">{$t('chats.wall.loading')}</p>
    {/if}

    {#if wall && !wall.configured}
      <p class="small">{$t('chats.wall.off')} {#if wall.canSetup}{$t('chats.wall.offAdmin')}{/if}</p>
    {:else if wall}
      <div class="stage">
        <!-- svelte-ignore a11y-no-noninteractive-tabindex -->
        <canvas
          bind:this={canvas}
          class="canvas"
          class:placing={wall.canPlace && !scrubbing && left === 0}
          tabindex="0"
          role="img"
          aria-label={$t('chats.wall.cell', { x: cursor.x, y: cursor.y })}
          on:click={click}
          on:keydown={key}
        ></canvas>
      </div>

      <div class="palette" role="group" aria-label={$t('chats.wall.pick')}>
        {#each PALETTE as c, i}
          <button type="button" class="sw" class:on={color === i} style="background:{c}" aria-pressed={color === i}
            aria-label={$t('chats.wall.color', { n: i + 1 })} title={$t('chats.wall.color', { n: i + 1 })} on:click={() => (color = i)}></button>
        {/each}
      </div>

      <p class="small status" aria-live="polite">
        {#if wall.closed}{$t('chats.wall.closed')}
        {:else if wall.needsModerator}{$t('chats.wall.needsModerator')}
        {:else if !wall.enabled}{$t('chats.wall.off')}
        {:else if !wall.canPlace}{$t('chats.wall.readonly')}
        {:else if limit.full}{$t('chats.wall.unconfirmedFull')}
        {:else if left > 0}{$t('chats.wall.wait', { time: clock(left) })}
        {:else}{$t('chats.wall.ready')}{/if}
      </p>

      {#if limit.max > 0 && limit.n > 0}<p class="small muted">{$t('chats.wall.unconfirmed', { n: limit.n, max: limit.max })}</p>{/if}
      {#if pend.some((v) => v === 1)}<p class="small faint">{$t('chats.wall.pending')}</p>{/if}

      <div class="line">
        <button type="button" class="ghost" on:click={play} disabled={total === 0}>{playing ? $t('chats.wall.pause') : $t('chats.wall.play')}</button>
        <input type="range" min="0" max={total} value={scrubbing ? k : total} aria-label={$t('chats.wall.scrub')} disabled={total === 0} on:input={scrub} />
        <span class="small muted nowrap">{$t('chats.wall.frame', { k: scrubbing ? k : total, n: total })}</span>
        <button type="button" class="ghost" on:click={save}>{$t('chats.wall.export')}</button>
      </div>
      {#if reduced || !timelapseAutoplay()}<p class="small faint">{$t('chats.wall.motion')}</p>{/if}
    {/if}

    {#if wall && wall.canSetup && !wall.closed}
      <form class="setup" on:submit|preventDefault={apply}>
        <h4>{$t('chats.wall.setup')}</h4>
        <label class="small"><input type="checkbox" bind:checked={enabled} /> {$t('chats.wall.enabled')}</label>
        <label class="small">{$t('chats.wall.side')}
          <input type="number" min={LIMITS.minSide} max={LIMITS.maxSide} bind:value={side} /></label>
        <label class="small">{$t('chats.wall.minutes')}
          <input type="number" min="0.2" max="1440" step="0.5" bind:value={minutes} /></label>
        <button type="submit">{$t('chats.wall.apply')}</button>
      </form>
    {/if}

    {#if wall && wall.canClear && !wall.closed && members.length}
      <form class="setup" on:submit|preventDefault={clearAuthor}>
        <h4>{$t('chats.wall.clearTitle')}</h4>
        <label class="small">{$t('chats.wall.clearPick')}
          <select bind:value={victim}>
            {#each members as m}<option value={m.peerId}>{m.peerId.slice(0, 8)} · {m.roleTitle || m.role}</option>{/each}
          </select></label>
        <button type="submit" class="ghost">{$t('chats.wall.clearDo')}</button>
      </form>
    {/if}

    {#if note}<p class="small ok" aria-live="polite">{note}</p>{/if}
    {#if error}<p class="error small" role="alert">{error}</p>{/if}
  </div>
</Modal>

<style>
  .wall { display: flex; flex-direction: column; gap: 10px; padding: 4px; max-width: 100%; }
  .head { display: flex; align-items: baseline; gap: 10px; }
  .head h3 { margin: 0; }
  .stage { display: flex; justify-content: center; }
  .canvas {
    max-width: 100%; height: auto; image-rendering: pixelated; border: 1px solid var(--border); border-radius: 6px;
    background: var(--surface-1); outline-offset: 3px;
  }
  .canvas.placing { cursor: crosshair; }
  .palette { display: grid; grid-template-columns: repeat(16, 1fr); gap: 4px; }
  .sw { height: 26px; border-radius: 5px; border: 1px solid var(--border); padding: 0; cursor: pointer; }
  .sw.on { outline: 2px solid var(--accent); outline-offset: 2px; }
  .status { min-height: 1.4em; }
  .line { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .line input[type='range'] { flex: 1; min-width: 120px; }
  .nowrap { white-space: nowrap; }
  .setup { display: flex; flex-wrap: wrap; align-items: end; gap: 12px; border-top: 1px solid var(--border); padding-top: 10px; }
  .setup h4 { width: 100%; margin: 0; }
  .setup label { display: flex; flex-direction: column; gap: 4px; }
  .setup input[type='number'] { width: 110px; }
  .ok { color: var(--accent); }
</style>
