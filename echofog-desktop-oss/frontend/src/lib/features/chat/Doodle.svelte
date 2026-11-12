<script>
  import { createEventDispatcher, afterUpdate, onDestroy } from 'svelte';
  import { t } from '../../i18n/index.js';
  import { GRID_W, GRID_H, PALETTE, MAX_STROKES, MAX_STROKE_POINTS } from '../../doodles.js';
  import { newDraft, beginStroke, extendStroke, endStroke, doodleEditFrames } from '../../doodles.js';
  import { doodleTimeline, doodleFrame, reducedMotionPreferred } from '../../stores/feed.js';

  /**
   * The canvas of a drawing (docs/protocol/v2/doodles.md). Editable: draw, pick a colour, erase,
   * undo and send the layer. Read-only: shows the chain of layers and can play it as it was drawn.
   */
  export let readonly = false;
  export let layers = []; // read-only chain, oldest layer first
  export let autoplay = true; // the caller turns this off for "reduce motion"
  export let width = 360;
  export let strokes = []; // editable: the strokes already made
  // the editor of an edit: the original's id, the layer being drawn and the lower layers of the
  // chain (all of them, not just the original), painted under the new stroke
  export let base = '';
  export let layer = 0;
  export let below = [];

  const dispatch = createEventDispatcher();
  let canvas;
  let tool = 'pen';
  let color = 2;
  let draft = null; // the drawing under the pointer: one clock for all of its strokes
  let note = '';
  let playhead = Infinity;
  let playing = false;
  let raf = 0;
  let started = 0;
  let startedOnce = false;

  $: timeline = doodleTimeline(layers);
  $: if (readonly && autoplay && layers.length && !startedOnce) {
    startedOnce = true;
    if (reducedMotionPreferred()) draw();
    else play();
  }

  /** Paints the visible part of each stroke. The eraser cuts its own canvas only. */
  function paint(ctx, items) {
    for (const { stroke: s, visible } of items) {
      const pts = s.points.slice(0, visible);
      if (!pts.length) continue;
      ctx.globalCompositeOperation = s.tool === 'eraser' ? 'destination-out' : 'source-over';
      ctx.strokeStyle = PALETTE[s.c] || PALETTE[0];
      ctx.fillStyle = PALETTE[s.c] || PALETTE[0];
      ctx.lineWidth = s.w;
      ctx.lineCap = 'round';
      ctx.lineJoin = 'round';
      if (pts.length === 1) {
        ctx.beginPath();
        ctx.arc(pts[0].x, pts[0].y, s.w / 2, 0, Math.PI * 2);
        ctx.fill();
        continue;
      }
      ctx.beginPath();
      ctx.moveTo(pts[0].x, pts[0].y);
      for (let i = 1; i < pts.length; i++) ctx.lineTo(pts[i].x, pts[i].y);
      ctx.stroke();
    }
    ctx.globalCompositeOperation = 'source-over';
  }

  function draw() {
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    ctx.clearRect(0, 0, GRID_W, GRID_H);
    ctx.fillStyle = '#ffffff';
    ctx.fillRect(0, 0, GRID_W, GRID_H);
    if (readonly) {
      const ms = Number.isFinite(playhead) ? playhead : Infinity;
      for (const frame of doodleFrame(layers, ms)) {
        const off = document.createElement('canvas');
        off.width = GRID_W;
        off.height = GRID_H;
        paint(off.getContext('2d'), frame.strokes);
        ctx.drawImage(off, 0, 0);
      }
      return;
    }
    const items = strokes.map((s) => ({ stroke: s, visible: s.points.length }));
    if (draft && draft.live) items.push({ stroke: draft.live, visible: draft.live.points.length });
    // Every layer is painted on its own canvas and then composited: an eraser cuts its own layer
    // only, and the lower layers stay visible through the hole (spec §3). An edit (base set) shows
    // the chain under it; a fresh drawing (base empty) has nothing below.
    for (const frame of doodleEditFrames(base ? below : [], layer, items.map((it) => it.stroke))) {
      const off = document.createElement('canvas');
      off.width = GRID_W;
      off.height = GRID_H;
      paint(off.getContext('2d'), frame.strokes);
      ctx.drawImage(off, 0, 0);
    }
  }

  afterUpdate(draw);

  /** Plays the ready picture from the start; a manual press works even with reduced motion. */
  export function play() {
    if (!readonly || !layers.length) return;
    cancelAnimationFrame(raf);
    playing = true;
    started = typeof performance !== 'undefined' ? performance.now() : Date.now();
    playhead = 0;
    const step = () => {
      playhead = (typeof performance !== 'undefined' ? performance.now() : Date.now()) - started;
      draw();
      if (playhead >= timeline.total) {
        playing = false;
        playhead = Infinity;
        draw();
        return;
      }
      raf = requestAnimationFrame(step);
    };
    raf = requestAnimationFrame(step);
  }

  onDestroy(() => cancelAnimationFrame(raf));

  function pos(e) {
    const r = canvas.getBoundingClientRect();
    return {
      x: Math.max(0, Math.min(GRID_W - 1, Math.round(((e.clientX - r.left) / r.width) * GRID_W))),
      y: Math.max(0, Math.min(GRID_H - 1, Math.round(((e.clientY - r.top) / r.height) * GRID_H))),
    };
  }

  const clock = () => (typeof performance !== 'undefined' ? performance.now() : Date.now());

  function down(e) {
    if (readonly) return;
    const now = clock();
    if (!draft) draft = newDraft(now, strokes);
    if (draft.strokes.length >= MAX_STROKES) {
      note = 'chats.doodleFull';
      return;
    }
    note = '';
    canvas.setPointerCapture?.(e.pointerId);
    const p = pos(e);
    beginStroke(draft, { at: now, x: p.x, y: p.y, tool, color, width: tool === 'eraser' ? 18 : 6 });
    draw();
  }

  function move(e) {
    if (!draft || !draft.live) return;
    const p = pos(e);
    const before = draft.live.points.length;
    extendStroke(draft, { at: clock(), x: p.x, y: p.y });
    if (draft.live.points.length >= MAX_STROKE_POINTS) note = 'chats.doodleFull';
    if (draft.live.points.length !== before) draw();
  }

  function up() {
    if (!draft || !draft.live) return;
    endStroke(draft);
    strokes = [...draft.strokes];
    draw();
  }

  function undo() {
    if (draft) {
      draft.strokes.pop();
      strokes = [...draft.strokes];
    } else {
      strokes = strokes.slice(0, -1);
    }
    note = '';
  }

  function clear() {
    if (draft) draft.strokes = [];
    strokes = [];
    note = '';
  }

  function send() {
    if (!strokes.length) return;
    dispatch('send', { strokes });
  }
</script>

<div class="doodle" class:readonly style="--dw:{width}px">
  <!-- svelte-ignore a11y-no-static-element-interactions -->
  <canvas
    bind:this={canvas}
    width={GRID_W}
    height={GRID_H}
    class:drawing={!readonly}
    role={readonly ? 'img' : undefined}
    aria-label={readonly ? $t('chats.doodle') : $t('chats.doodleHint')}
    on:pointerdown={down}
    on:pointermove={move}
    on:pointerup={up}
    on:pointercancel={up}
    on:pointerleave={up}
  ></canvas>
  {#if !readonly}
    <div class="tools">
      <div class="palette" role="group" aria-label={$t('chats.doodleColour')}>
        {#each PALETTE as swatch, i}
          <button type="button" class="swatch" class:on={color === i && tool === 'pen'} style="background:{swatch}"
            title={$t('chats.doodleColourN', { n: i })} aria-label={$t('chats.doodleColourN', { n: i })}
            on:click={() => { color = i; tool = 'pen'; note = ''; }}></button>
        {/each}
      </div>
      <div class="acts">
        <button type="button" class="tool" class:on={tool === 'eraser'} title={$t('chats.doodleEraser')} aria-label={$t('chats.doodleEraser')}
          on:click={() => { tool = tool === 'eraser' ? 'pen' : 'eraser'; note = ''; }}>⌫</button>
        <button type="button" class="tool" title={$t('chats.doodleUndo')} aria-label={$t('chats.doodleUndo')} on:click={undo}>↶</button>
        <button type="button" class="tool" title={$t('chats.doodleClear')} aria-label={$t('chats.doodleClear')} on:click={clear}>✕</button>
      </div>
    </div>
    {#if note}<p class="note small">{$t(note)}</p>{/if}
    <div class="sendrow">
      <button type="button" class="ghost small" on:click={() => dispatch('close')}>{$t('common.cancel')}</button>
      <button type="button" class="primary small" disabled={!strokes.length} on:click={send}>{$t('chats.doodleSend')}</button>
    </div>
  {/if}
</div>

<style>
  .doodle {
    width: min(100%, var(--dw));
    margin: 6px 0;
  }
  canvas {
    display: block;
    width: 100%;
    height: auto;
    aspect-ratio: 4 / 3;
    background: #fff;
    border: 1px solid var(--border);
    border-radius: var(--r-md);
    touch-action: none;
  }
  canvas.drawing { cursor: crosshair; }
  .tools {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
    justify-content: space-between;
    margin-top: 6px;
  }
  .palette { display: flex; flex-wrap: wrap; gap: 4px; }
  .swatch {
    width: 20px;
    height: 20px;
    padding: 0;
    border-radius: 50%;
    border: 2px solid var(--border);
    cursor: pointer;
  }
  .swatch.on { outline: 2px solid var(--accent); outline-offset: 1px; }
  .acts { display: flex; gap: 4px; }
  .tool {
    min-width: 28px;
    height: 28px;
    padding: 0 6px;
    border: 1px solid var(--border);
    border-radius: var(--r-sm);
    background: var(--surface-2);
    color: var(--text);
    cursor: pointer;
  }
  .tool.on { border-color: var(--accent); color: var(--accent-fg); background: var(--accent-soft); }
  .sendrow { display: flex; justify-content: flex-end; gap: 6px; margin-top: 6px; }
  .note { margin: 4px 0 0; color: var(--muted); }
</style>
