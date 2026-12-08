<script>
  import { writable } from 'svelte/store';
  import { panelHidden } from '../../stores/panels.js';
  import { DUR, CLOSE_SHARE, get, reduced } from '../../motion.js';

  /** Holds a side column (the list of personal chats, a space's channels). Shown, it is the column in
   *  place. Hidden, it is a 12 px strip by the rail: the pointer on it slides the column over the
   *  content, leaving it slides it away, a click pins it back. */
  export let kind = 'personal'; // personal | space
  export let label = '';
  export let off = false; // a window with no room for it: always the column in place, filling the width

  $: hidden = off ? writable(false) : panelHidden[kind];
  let peek = false;
  let timer;
  function enter() { clearTimeout(timer); peek = true; }
  // the column slides away: it stays in place for the time of the slide out, shorter than the slide in
  let closing = false;
  let closer;
  function leave() { clearTimeout(timer); timer = setTimeout(() => { peek = false; slideOut(); }, 220); }
  function slideOut() {
    clearTimeout(closer);
    if (get(reduced)) { closing = false; return; }
    closing = true;
    closer = setTimeout(() => (closing = false), Math.round(DUR('--dur-slow') * CLOSE_SHARE));
  }
  $: if (!$hidden) { peek = false; closing = false; }
</script>

<!-- svelte-ignore a11y-no-static-element-interactions -->
<div class="host" class:hidden={$hidden} class:peek class:off on:mouseenter={() => $hidden && enter()} on:mouseleave={() => $hidden && leave()} on:focusin={() => $hidden && enter()}>
  {#if $hidden}
    <button class="strip" aria-label={label} title={label} on:click={() => hidden.set(false)}><span></span></button>
  {/if}
  <div class="body" class:closing hidden={$hidden && !peek && !closing}><slot /></div>
</div>

<style>
  .host.off { flex: 1; width: 100%; min-width: 0; }
  .host.off .body { flex: 1; min-width: 0; }
  .host { flex: none; display: flex; min-height: 0; height: 100%; }
  .host .body { display: flex; min-height: 0; height: 100%; }
  .host .body[hidden] { display: none; }
  .host.hidden { position: relative; width: 12px; background: var(--surface-1); border-right: 1px solid var(--border); }
  .strip { position: absolute; inset: 0; width: 12px; padding: 0; border: none; border-radius: 0; background: transparent; cursor: pointer; display: grid; place-items: center; }
  .strip:hover:not(:disabled) { background: var(--hover); border: none; }
  .strip span { width: 3px; height: 32px; border-radius: 3px; background: var(--border-strong); }
  .strip:hover span { background: var(--accent); }
  .host.hidden .body { position: absolute; left: 0; top: 0; bottom: 0; z-index: 30; box-shadow: var(--shadow-lg); }
  /* motion-1b */
  .host.hidden .body { animation: ph-in var(--dur-slow) var(--ease-out); }
  .host.hidden .body.closing { animation: ph-out calc(var(--dur-slow) * 0.7) var(--ease-in) forwards; pointer-events: none; }
  @keyframes ph-in { from { transform: translateX(-24px); } to { transform: none; } }
  @keyframes ph-out { from { opacity: 1; transform: none; } to { opacity: 0; transform: translateX(-24px); } }
  /* /motion-1b */
</style>
