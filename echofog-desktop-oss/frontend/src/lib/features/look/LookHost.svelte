<script>
  /** Keeps the panel "Appearance" in the app once; it is drawn only while open (stores/lookpanel.js). */
  import { lookOpen } from '../../stores/lookpanel.js';
  import LookPanel from './LookPanel.svelte';
</script>

{#if $lookOpen}<LookPanel />{/if}
