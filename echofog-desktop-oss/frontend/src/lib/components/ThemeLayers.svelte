<script>
  /**
   * The place of the layers of a window: the user's own background (a colour, a picture, a muted video in a loop or a 3D scene,
   * LOOK-5..7) and, later, the effects of themes. One per window of the app, inserted once: the whole window, the rail, the list,
   * the chat. Empty and out of the layout while nothing is chosen. A picture or a video comes from the window's own store as a blob:
   * address, made when the layer needs it. A video and a scene move only while the window is shown, the layer is on screen, no call
   * runs and the motion is "full" (and, for a scene, the switch of the tab is on); otherwise they stand on a frame. A scene is drawn
   * by the shared loop of the app (30 frames a second, no frame loop of ours), at 0.6 of the size in a big window, and it comes
   * back by itself when the browser takes the WebGL context away.
   */
  import { onMount, onDestroy } from 'svelte';
  import { zones, bgVersion, zoneStyle } from '../stores/zones.js';
  import { getBg, shouldPlay } from '../bgfiles.js';
  import { level } from '../motion.js';
  import { isCallActive } from '../stores/call.store.js';
  import { animate } from './call/backdrops/loop.js';
  import { glMake, SH } from '../shaders.js';
  import { canvasSize, parseRgb } from '../glscene.js';
  import { accent } from '../stores/accent.js';
  import { skin } from '../stores/skin.js';
  import { theme } from '../stores/theme.js';

  export let zone = 'chat'; // 'all' | 'rail' | 'list' | 'chat'

  let url = '';
  let token = 0;
  let layer;
  let vid;
  let cv;
  let gl = null;
  let stop = null;
  let rgb = [128, 128, 128];
  let hidden = typeof document !== 'undefined' && document.hidden;
  let visible = true;
  let io;
  let ro;

  $: z = $zones.zones[zone];
  $: st = zoneStyle(z);
  $: scene = z && z.type === 'scene' ? z.scene : '';
  $: pull(z && z.type, $bgVersion);
  $: play = shouldPlay({ hidden, level: $level, inCall: $isCallActive, visible });
  $: if (vid) { if (play) { const p = vid.play(); if (p && p.catch) p.catch(() => {}); } else vid.pause(); }
  $: build(scene, cv);
  $: running = !!gl && play && $zones.anim;
  $: sync(running, gl);
  $: readAccent($accent, $skin, $theme);

  function drop() {
    if (url) URL.revokeObjectURL(url);
    url = '';
  }

  async function pull(type) {
    const mine = ++token;
    if (type !== 'image' && type !== 'video') { drop(); return; }
    const blob = await getBg(zone);
    if (mine !== token) return;
    drop();
    if (blob) url = URL.createObjectURL(blob);
  }

  function readAccent() {
    if (!layer) return;
    try {
      const p = document.createElement('i');
      p.style.color = 'var(--accent)';
      layer.append(p);
      rgb = parseRgb(getComputedStyle(p).color);
      p.remove();
      if (gl && !running) still();
    } catch (_) { /* keep the last colour */ }
  }

  // each layer has a function of its own: the loop keeps its callbacks by identity
  // time counts from the first frame of this layer: a clock of hours would cost the shader its precision
  let began = null;
  const tick = (t) => { if (began === null) began = t; draw(t - began); };

  function draw(t) {
    if (!gl || !cv || !layer) return;
    const r = layer.getBoundingClientRect();
    const s = canvasSize(r.width, r.height);
    if (cv.width !== s.w || cv.height !== s.h) { cv.width = s.w; cv.height = s.h; }
    gl.draw(t + SH[scene].t0, rgb);
  }

  const still = () => draw(0);

  // the events of a canvas that is already gone (its context was killed on purpose) are not ours any more
  function lost(e) {
    if (e.target !== cv) return;
    e.preventDefault(); // lets the browser give the context back
    if (stop) { stop(); stop = null; }
    gl = null;
  }
  function restored(e) { if (e.target === cv) build(scene, cv, true); }

  function release() {
    if (stop) { stop(); stop = null; }
    if (gl) { gl.kill(); gl = null; }
  }

  function build(id, el, again) {
    if (gl && !again) release();
    if (!id || !el) return;
    if (el.dataset.scene !== id) return; // the canvas of the scene before: its context is gone, the new canvas is on its way
    if (!el.__look) {
      el.addEventListener('webglcontextlost', lost);
      el.addEventListener('webglcontextrestored', restored);
      el.__look = true;
    }
    gl = glMake(el, id); // null when WebGL is not there: the layer stays empty
    if (gl && !running) still();
  }

  function sync(on) {
    if (stop) { stop(); stop = null; }
    if (!gl) return;
    if (on) stop = animate(tick);
    else still();
  }

  const seen = () => { hidden = document.hidden; };

  onMount(() => {
    document.addEventListener('visibilitychange', seen);
    if (typeof IntersectionObserver !== 'undefined' && layer) {
      io = new IntersectionObserver((es) => { visible = es[es.length - 1].isIntersecting; });
      io.observe(layer);
    }
    if (typeof ResizeObserver !== 'undefined' && layer) {
      ro = new ResizeObserver(() => { if (gl && !running) still(); });
      ro.observe(layer);
    }
    readAccent();
  });
  onDestroy(() => {
    token++;
    drop();
    release();
    if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', seen);
    if (io) io.disconnect();
    if (ro) ro.disconnect();
  });
</script>

<div class="look-layers" class:own={!!st} data-zone={zone} data-ubg={st ? '' : null} aria-hidden="true" bind:this={layer}
  style={st ? `--dim:${st.dim};--blur:${st.blur}px;--sc:${st.scale};${st.bg ? 'background:' + st.bg : ''}` : ''}>
  {#if st && url && z.type === 'image'}<img src={url} alt="" />{/if}
  {#if st && url && z.type === 'video'}<video src={url} bind:this={vid} muted loop playsinline preload="auto"></video>{/if}
  {#if st && scene}{#key scene}<canvas bind:this={cv} data-scene={scene}></canvas>{/key}{/if}
</div>

<style>
  .look-layers { position: absolute; inset: 0; z-index: 0; overflow: hidden; pointer-events: none; }
  .look-layers:empty { display: none; }
  .look-layers.own { z-index: -1; display: block; }
  .look-layers.own::after { content: ''; position: absolute; inset: 0; background: black; opacity: var(--dim, 0); }
  img, video, canvas { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; filter: blur(var(--blur, 0px)); transform: scale(var(--sc, 1)); }
</style>
