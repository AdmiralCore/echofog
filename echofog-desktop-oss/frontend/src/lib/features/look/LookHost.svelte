<script>
  /** Keeps the panel "Appearance" in the app once; it is drawn only while open (stores/lookpanel.js). */
  import { onMount } from 'svelte';
  import { lookOpen } from '../../stores/lookpanel.js';
  import { skin } from '../../stores/skin.js';
  import { resolvedTheme } from '../../stores/theme.js';
  import { refreshLook } from '../../stores/look.js';
  import { chats, activeId } from '../../stores/chats.js';
  import { on } from '../../api.js';
  import { showGroupLooks, groupLooks, loadGroupLook, syncGroupLook } from '../../stores/grouplook.js';
  import LookPanel from './LookPanel.svelte';

  // a theme or a scheme changes the background the ink of an own bubble colour is worked out against (LOOK-4b):
  // once the page has taken the new theme, the ink is worked out again
  onMount(() => {
    const again = () => queueMicrotask(() => requestAnimationFrame(refreshLook));
    const a = skin.subscribe(again);
    const b = resolvedTheme.subscribe(again);
    return () => { a(); b(); };
  });

  // the look of the open group (PRESET-2-UI): read once per group, read again when the group says it changed; shown while its space is open
  $: openGroup = (($chats || []).find((c) => c.id === $activeId) || {}).groupId || '';
  $: if (openGroup && $showGroupLooks && !($groupLooks || {})[openGroup] && !asked[openGroup]) { asked[openGroup] = true; loadGroupLook(openGroup); }
  $: syncGroupLook(openGroup, $showGroupLooks, $groupLooks);
  const asked = {};
  onMount(() => on('group:event', (ev) => {
    if (ev && ev.kind === 'look' && ev.groupId) loadGroupLook(ev.groupId);
  }));
</script>

{#if $lookOpen}<LookPanel />{/if}
