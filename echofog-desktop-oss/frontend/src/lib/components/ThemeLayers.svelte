<script>
  /**
   * The place of the layers of a window: the user's own background (a colour, a picture, a muted video in a loop or a 3D scene,
   * LOOK-5..7) and the effects of themes (LOOK-8 and later). One per window of the app, inserted once: the whole window, the rail,
   * the list, the chat. Empty and out of the layout while nothing is chosen and the theme has no effects.
   *
   * Own background: a picture or a video comes from the window's own store as a blob: address, made when the layer needs it. A video
   * and a scene move only while the window is shown, the layer is on screen, no call runs and the motion is "full" (and, for a scene,
   * the switch of the tab is on); otherwise they stand on a frame. A scene is drawn by the shared loop of the app (30 frames a
   * second, no frame loop of ours), at 0.6 of the size in a big window, and it comes back by itself when the browser takes the WebGL
   * context away.
   *
   * Effects of themes: the particles of the theme of this zone are drawn on two canvases, behind the panel's content and in front of
   * it, on the same shared loop. They stand while the window is hidden, a call carries a picture, or this layer is not on screen; with
   * the switch "Theme effects" off or reduced motion there is no canvas; with moderate motion the layers stand and there are no
   * particles. A theme without particles draws nothing: no canvas, no cost.
   */
  import { onMount, onDestroy } from 'svelte';
  import '../../effects.css';
  import { zones, bgVersion, zoneStyle } from '../stores/zones.js';
  import { getBg, shouldPlay } from '../bgfiles.js';
  import { createVideoGuard } from '../videoguard.js';
  import { level } from '../motion.js';
  import { isCallActive } from '../stores/call.store.js';
  import { animate } from './call/backdrops/loop.js';
  import { glMake, SH } from '../shaders.js';
  import { canvasSize, parseRgb } from '../glscene.js';
  import { accent } from '../stores/accent.js';
  import { skin } from '../stores/skin.js';
  import { theme } from '../stores/theme.js';
  import { fxMode, fxHaltedStore, callBusyStore } from '../stores/fx.js';
  import { callState } from '../services/call.service.js';
  import { callBusy } from '../effects/rules.js';
  import { systemsFor, buildSystem, stepSystem } from '../effects/particles.js';
  import { hex2rgb } from '../color.js';
  import { isLandscape } from '../look/art.js';
  import { createStuckTimer, watchDpr } from '../scenelife.js';

  export let zone = 'chat'; // 'all' | 'rail' | 'list' | 'chat'

  let url = '';
  let token = 0;
  let layer;
  let vid;
  let guard = null;
  let cv;
  let gl = null;
  let glOn = null; // the canvas and the scene the context was made for
  let glScene = '';
  let stop = null;
  let rgb = [128, 128, 128];
  let hidden = typeof document !== 'undefined' && document.hidden;
  let visible = true;
  let io;
  let ro;
  let unDpr = () => {};

  // a context the browser does not give back: the canvas is made anew, a few times at most (LOOK-RESIZE-1)
  const MAX_REMOUNT = 3;
  let remount = 0;
  let remountOf = '';
  let lastT = 0;
  const stuck = createStuckTimer(() => { if (remount < MAX_REMOUNT) remount += 1; });

  // effects of themes
  let back;
  let front;
  let w = 0;
  let h = 0;
  let systems = [];
  let builtFor = '';
  let fxStop = null;
  let acc = '255,255,255';
  let fxTick = 0;

  $: z = $zones.zones[zone];
  $: st = zoneStyle(z);
  $: scene = z && z.type === 'scene' ? z.scene : '';
  // a new blob: address only when the type or the files change: a touch of the zone (a slider, the animations switch) must not
  // make the video element load again and stand paused
  $: bgKey = (z && z.type) + '|' + $bgVersion;
  $: pull(bgKey);
  $: play = shouldPlay({ hidden, level: $level, inCall: $isCallActive, visible });
  $: watchVideo(vid);
  $: if (guard) guard.setWant(play);
  $: if (scene !== remountOf) { remountOf = scene; remount = 0; }
  $: build(scene, cv);
  $: running = !!gl && play && $zones.anim;
  $: sync(running, gl);
  $: readAccent($accent, $skin, $theme);

  // the call state tells whether a call carries a picture (all layers write the same value)
  $: callBusyStore.set(callBusy($callState));
  $: wanted = $fxMode === 'on' ? systemsFor($skin, zone) : [];
  $: live = wanted.length > 0;
  $: syncFx(live, wanted, $fxHaltedStore, visible, w, h, back, front);

  function drop() {
    if (url) URL.revokeObjectURL(url);
    url = '';
  }

  // the guard looks after the video element: it plays again after every pause when the conditions allow, repeats a refused play()
  // with a back-off, wakes a video the web view held, and restarts one that stands for more than 3 s (videoguard.js)
  function watchVideo(el) {
    if (guard && guard.video === el) return;
    if (guard) guard.destroy();
    guard = el ? createVideoGuard(el) : null;
    if (guard) guard.setWant(play);
  }

  async function pull(key) {
    const type = key.split('|')[0];
    const mine = ++token;
    if (type !== 'image' && type !== 'video') { drop(); return; }
    const blob = await getBg(zone);
    if (mine !== token) return;
    const old = url;
    url = blob ? URL.createObjectURL(blob) : '';
    if (guard) guard.sourceChanged();
    // the element still holds the old address until the page is drawn again: it is let go a little later
    if (old) setTimeout(() => URL.revokeObjectURL(old), 2000);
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
    const s = canvasSize(r.width, r.height, window.devicePixelRatio);
    // through an alias: an assignment through the bound `cv` tells Svelte the canvas changed, build() runs again and lets the context
    // of the canvas on screen go, and a canvas whose context was let go is a grey box that never comes back (LOOK-RESIZE-1)
    const el = cv;
    if (el.width !== s.w || el.height !== s.h) { el.width = s.w; el.height = s.h; }
    lastT = t;
    gl.draw(t + SH[scene].t0, rgb);
  }

  const still = () => draw(0);
  // after a change of size or of screen scale a frame is drawn at once, also when the shared loop has switched this layer off
  const redraw = () => { if (gl) draw(running ? lastT : 0); };

  // the events of a canvas that is already gone (its context was killed on purpose) are not ours any more
  function lost(e) {
    if (e.target !== cv) return;
    e.preventDefault(); // lets the browser give the context back
    if (stop) { stop(); stop = null; }
    gl = null;
    stuck.arm();
  }
  function restored(e) { if (e.target === cv) build(scene, cv, true); }

  function release() {
    stuck.disarm();
    if (stop) { stop(); stop = null; }
    if (gl) { gl.kill(); gl = null; }
  }

  function build(id, el, again) {
    if (gl && !again && el === glOn && id === glScene) return; // nothing changed: one canvas keeps one context
    if (gl && !again) release();
    if (!id || !el) return;
    if (el.dataset.scene !== id) return; // the canvas of the scene before: its context is gone, the new canvas is on its way
    if (!el.__look) {
      el.addEventListener('webglcontextlost', lost);
      el.addEventListener('webglcontextrestored', restored);
      el.__look = true;
    }
    gl = glMake(el, id); // null when WebGL is not there: the layer stays empty
    glOn = el; glScene = id;
    if (gl) stuck.disarm();
    else if (again) stuck.arm();
    if (gl && !running) still();
  }

  function sync(on) {
    if (stop) { stop(); stop = null; }
    if (!gl) return;
    if (on) stop = animate(tick);
    else still();
  }

  // ---- effects of themes
  function readFxAccent() {
    try {
      const v = getComputedStyle(document.documentElement).getPropertyValue('--accent').trim();
      if (/^#[0-9a-f]{3,6}$/i.test(v)) return hex2rgb(v).join(',');
      const m = /rgba?\(\s*(\d+)[ ,]+(\d+)[ ,]+(\d+)/.exec(v);
      if (m) return `${m[1]},${m[2]},${m[3]}`;
    } catch (_) { /* no styles */ }
    return '255,255,255';
  }

  function measure() {
    if (!layer) return;
    w = layer.clientWidth;
    h = layer.clientHeight;
  }

  function haltFx() {
    if (fxStop) { fxStop(); fxStop = null; }
  }

  function syncFx() {
    if (!live || !back || !front || w <= 0 || h <= 0) {
      haltFx();
      systems = [];
      builtFor = '';
      return;
    }
    const key = `${$skin}|${zone}|${w}x${h}`;
    if (key !== builtFor) {
      builtFor = key;
      back.width = front.width = w;
      back.height = front.height = h;
      const box = { x: 0, y: 0, w, h };
      const win = { w: window.innerWidth, h: window.innerHeight };
      systems = wanted.map((s) => buildSystem(s, box, win));
      acc = readFxAccent();
    }
    const run = !$fxHaltedStore && visible;
    if (run && !fxStop) {
      const cb = back.getContext('2d');
      const cf = front.getContext('2d');
      fxStop = animate(function themeEffects() {
        if (++fxTick % 60 === 0) acc = readFxAccent();
        cb.clearRect(0, 0, w, h);
        cf.clearRect(0, 0, w, h);
        for (const s of systems) stepSystem(s.front ? cf : cb, s, acc);
        cb.shadowBlur = cf.shadowBlur = 0;
      });
    } else if (!run) {
      haltFx();
    }
  }

  const seen = () => { hidden = document.hidden; };

  onMount(() => {
    document.addEventListener('visibilitychange', seen);
    measure();
    if (typeof IntersectionObserver !== 'undefined' && layer) {
      io = new IntersectionObserver((es) => { visible = es[es.length - 1].isIntersecting; });
      io.observe(layer);
    }
    if (typeof ResizeObserver !== 'undefined' && layer) {
      ro = new ResizeObserver(() => { measure(); redraw(); });
      ro.observe(layer);
    }
    unDpr = watchDpr(window, () => { measure(); redraw(); });
    readAccent();
  });
  onDestroy(() => {
    token++;
    if (guard) { guard.destroy(); guard = null; }
    drop();
    release();
    haltFx();
    if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', seen);
    if (io) io.disconnect();
    if (ro) ro.disconnect();
    unDpr();
    stuck.disarm();
  });
</script>

<div class="look-layers" class:own={!!st} data-zone={zone} data-ubg={st ? '' : null} aria-hidden="true" bind:this={layer}
  style={st ? `--dim:${st.dim};--blur:${st.blur}px;--sc:${st.scale};${st.bg ? 'background:' + st.bg : ''}` : ''}>
  {#if st && url && z.type === 'image'}<img src={url} alt="" />{/if}
  {#if st && url && z.type === 'video'}<video src={url} bind:this={vid} muted loop playsinline preload="auto"></video>{/if}
  {#if st && scene}{#key remount}{#key scene}<canvas class="bg-scene" bind:this={cv} data-scene={scene}></canvas>{/key}{/key}{/if}
  {#if zone === 'all' && !st && isLandscape($skin)}<div class="look-scene"><i class="a"></i><i class="b"></i><i class="c"></i><i class="d"></i></div>{/if}
  {#if live}<canvas class="fx-canvas" bind:this={back}></canvas>{/if}
</div>
{#if live}
  <div class="look-front" data-zone={zone} aria-hidden="true"><canvas class="fx-canvas" bind:this={front}></canvas></div>
{/if}

<style>
  .look-layers { position: absolute; inset: 0; z-index: 0; overflow: hidden; pointer-events: none; }
  .look-layers:empty { display: none; }
  .look-layers.own { z-index: -1; display: block; }
  .look-layers.own::after { content: ''; position: absolute; inset: 0; background: black; opacity: var(--dim, 0); }
  .look-front { position: absolute; inset: 0; z-index: 3; overflow: hidden; pointer-events: none; }
  img, video, .bg-scene { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; filter: blur(var(--blur, 0px)); transform: scale(var(--sc, 1)); }
  .fx-canvas { display: block; width: 100%; height: 100%; }
  .look-layers .fx-canvas { position: absolute; inset: 0; }
</style>
