<script>
  /**
   * The place of the layers of a window: the user's own background (a colour, a picture or a muted video in a loop, LOOK-5/6) and,
   * later, the effects of themes. One per window of the app, inserted once: the whole window, the rail, the list, the chat. Empty and
   * out of the layout while nothing is chosen. The picture or video comes from the window's own store as a blob: address, made when
   * the layer needs it. The video stands (on its frame) when the window is hidden, the layer is off screen, a call runs or the motion
   * is not "full"; it needs no frame loop of ours.
   */
  import { onMount, onDestroy } from 'svelte';
  import { zones, bgVersion, zoneStyle } from '../stores/zones.js';
  import { getBg, shouldPlay } from '../bgfiles.js';
  import { level } from '../motion.js';
  import { isCallActive } from '../stores/call.store.js';

  export let zone = 'chat'; // 'all' | 'rail' | 'list' | 'chat'

  let url = '';
  let token = 0;
  let layer;
  let vid;
  let hidden = typeof document !== 'undefined' && document.hidden;
  let visible = true;
  let io;

  $: z = $zones.zones[zone];
  $: st = zoneStyle(z);
  $: pull(z && z.type, $bgVersion);
  $: play = shouldPlay({ hidden, level: $level, inCall: $isCallActive, visible });
  $: if (vid) { if (play) { const p = vid.play(); if (p && p.catch) p.catch(() => {}); } else vid.pause(); }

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

  const seen = () => { hidden = document.hidden; };

  onMount(() => {
    document.addEventListener('visibilitychange', seen);
    if (typeof IntersectionObserver !== 'undefined' && layer) {
      io = new IntersectionObserver((es) => { visible = es[es.length - 1].isIntersecting; });
      io.observe(layer);
    }
  });
  onDestroy(() => {
    token++;
    drop();
    if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', seen);
    if (io) io.disconnect();
  });
</script>

<div class="look-layers" class:own={!!st} data-zone={zone} data-ubg={st ? '' : null} aria-hidden="true" bind:this={layer}
  style={st ? `--dim:${st.dim};--blur:${st.blur}px;--sc:${st.scale};${st.bg ? 'background:' + st.bg : ''}` : ''}>
  {#if st && url && z.type === 'image'}<img src={url} alt="" />{/if}
  {#if st && url && z.type === 'video'}<video src={url} bind:this={vid} muted loop playsinline preload="auto"></video>{/if}
</div>

<style>
  .look-layers { position: absolute; inset: 0; z-index: 0; overflow: hidden; pointer-events: none; }
  .look-layers:empty { display: none; }
  .look-layers.own { z-index: -1; display: block; }
  .look-layers.own::after { content: ''; position: absolute; inset: 0; background: black; opacity: var(--dim, 0); }
  img, video { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; filter: blur(var(--blur, 0px)); transform: scale(var(--sc, 1)); }
</style>
