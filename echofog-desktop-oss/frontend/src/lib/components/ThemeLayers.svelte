<script>
  /**
   * The place of the layers of a window: backdrop and effects of themes and of the user's own background (LOOK-5 and later).
   * One per window of the app, inserted once: the rail, the list, the chat.
   *
   * Effects of themes (LOOK-8): the particles of the theme of this zone are drawn on two canvases, behind the panel's
   * content and in front of it, on the shared frame loop (call/backdrops/loop.js, 30 frames a second, no loop of its own).
   * They stand while the window is hidden, a call carries a picture, or this layer is not on screen; with the switch "Theme
   * effects" off or reduced motion there is no canvas; with moderate motion the layers stand and there are no particles.
   * A theme without particles (the default look, Lamp and the plain themes) draws nothing: no canvas, no cost.
   */
  import { onMount, onDestroy } from 'svelte';
  import '../../effects.css';
  import { skin } from '../stores/skin.js';
  import { fxMode, fxHaltedStore, callBusyStore } from '../stores/fx.js';
  import { callState } from '../services/call.service.js';
  import { callBusy } from '../effects/rules.js';
  import { systemsFor, buildSystem, stepSystem } from '../effects/particles.js';
  import { hex2rgb } from '../color.js';
  import { animate } from './call/backdrops/loop.js';

  export let zone = 'chat'; // 'rail' | 'list' | 'chat'

  let host;
  let back;
  let front;
  let w = 0;
  let h = 0;
  let visible = true;
  let systems = [];
  let builtFor = '';
  let stop = null;
  let ro = null;
  let io = null;
  let acc = '255,255,255';
  let tick = 0;

  // the call state tells whether a call carries a picture (all three layers write the same value)
  $: callBusyStore.set(callBusy($callState));

  $: wanted = $fxMode === 'on' ? systemsFor($skin, zone) : [];
  $: live = wanted.length > 0;
  $: sync(live, wanted, $fxHaltedStore, visible, w, h, back, front);

  function readAccent() {
    try {
      const v = getComputedStyle(document.documentElement).getPropertyValue('--accent').trim();
      if (/^#[0-9a-f]{3,6}$/i.test(v)) return hex2rgb(v).join(',');
      const m = /rgba?\(\s*(\d+)[ ,]+(\d+)[ ,]+(\d+)/.exec(v);
      if (m) return `${m[1]},${m[2]},${m[3]}`;
    } catch (_) { /* no styles */ }
    return '255,255,255';
  }

  function measure() {
    if (!host) return;
    w = host.clientWidth;
    h = host.clientHeight;
  }

  function halt() {
    if (stop) { stop(); stop = null; }
  }

  function sync() {
    if (!live || !back || !front || w <= 0 || h <= 0) {
      halt();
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
      acc = readAccent();
    }
    const run = !$fxHaltedStore && visible;
    if (run && !stop) {
      const cb = back.getContext('2d');
      const cf = front.getContext('2d');
      stop = animate(function themeEffects() {
        if (++tick % 60 === 0) acc = readAccent();
        cb.clearRect(0, 0, w, h);
        cf.clearRect(0, 0, w, h);
        for (const s of systems) stepSystem(s.front ? cf : cb, s, acc);
        cb.shadowBlur = cf.shadowBlur = 0;
      });
    } else if (!run) {
      halt();
    }
  }

  onMount(() => {
    measure();
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(measure);
      ro.observe(host);
    }
    if (typeof IntersectionObserver !== 'undefined') {
      io = new IntersectionObserver((entries) => { visible = entries.some((e) => e.isIntersecting); });
      io.observe(host);
    }
  });
  onDestroy(() => {
    halt();
    ro?.disconnect();
    io?.disconnect();
  });
</script>

<div class="look-layers" data-zone={zone} aria-hidden="true" bind:this={host}>
  {#if live}<canvas class="fx-canvas" bind:this={back}></canvas>{/if}
</div>
{#if live}
  <div class="look-front" data-zone={zone} aria-hidden="true"><canvas class="fx-canvas" bind:this={front}></canvas></div>
{/if}

<style>
  .look-layers { position: absolute; inset: 0; z-index: 0; overflow: hidden; pointer-events: none; }
  .look-layers:empty { display: none; }
  .look-front { position: absolute; inset: 0; z-index: 3; overflow: hidden; pointer-events: none; }
  .fx-canvas { display: block; width: 100%; height: 100%; }
</style>
