<script>
  /**
   * The place of the layers of a window: the user's own background (a colour or a picture, LOOK-5) and, later, the effects of
   * themes. One per window of the app, inserted once: the whole window, the rail, the list, the chat. Empty and out of the layout
   * while nothing is chosen. The picture comes from the window's own store as a blob: address, made when the layer needs it.
   */
  import { onDestroy } from 'svelte';
  import { zones, bgVersion, zoneStyle } from '../stores/zones.js';
  import { getBg } from '../bgfiles.js';

  export let zone = 'chat'; // 'all' | 'rail' | 'list' | 'chat'

  let url = '';
  let token = 0;

  $: z = $zones.zones[zone];
  $: st = zoneStyle(z);
  $: pull(z && z.type, $bgVersion);

  function drop() {
    if (url) URL.revokeObjectURL(url);
    url = '';
  }

  async function pull(type) {
    const mine = ++token;
    if (type !== 'image') { drop(); return; }
    const blob = await getBg(zone);
    if (mine !== token) return;
    drop();
    if (blob) url = URL.createObjectURL(blob);
  }

  onDestroy(() => { token++; drop(); });
</script>

<div class="look-layers" class:own={!!st} data-zone={zone} data-ubg={st ? '' : null} aria-hidden="true"
  style={st ? `--dim:${st.dim};--blur:${st.blur}px;--sc:${st.scale};${st.bg ? 'background:' + st.bg : ''}` : ''}>
  {#if st && url}<img src={url} alt="" />{/if}
</div>

<style>
  .look-layers { position: absolute; inset: 0; z-index: 0; overflow: hidden; pointer-events: none; }
  .look-layers:empty { display: none; }
  .look-layers.own { z-index: -1; display: block; }
  .look-layers.own::after { content: ''; position: absolute; inset: 0; background: black; opacity: var(--dim, 0); }
  img { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; filter: blur(var(--blur, 0px)); transform: scale(var(--sc, 1)); }
</style>
