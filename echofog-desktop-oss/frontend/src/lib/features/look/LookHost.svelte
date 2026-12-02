<script>
  /** Keeps the panel "Appearance" in the app once; it is drawn only while open (stores/lookpanel.js). */
  import { onMount } from 'svelte';
  import { lookOpen } from '../../stores/lookpanel.js';
  import { skin } from '../../stores/skin.js';
  import { resolvedTheme } from '../../stores/theme.js';
  import { refreshLook } from '../../stores/look.js';
  import LookPanel from './LookPanel.svelte';

  // a theme or a scheme changes the background the ink of an own bubble colour is worked out against (LOOK-4b):
  // once the page has taken the new theme, the ink is worked out again
  onMount(() => {
    const again = () => queueMicrotask(() => requestAnimationFrame(refreshLook));
    const a = skin.subscribe(again);
    const b = resolvedTheme.subscribe(again);
    return () => { a(); b(); };
  });
</script>

{#if $lookOpen}<LookPanel />{/if}
