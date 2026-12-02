<script>
  /**
   * The place of the layers of a window: backdrop and effects of themes and of the user's own background (LOOK-5 and later).
   * One per window of the app, inserted once: the rail, the list, the chat. Empty for now and out of the layout.
   */
  export let zone = 'chat'; // 'rail' | 'list' | 'chat'
</script>

<div class="look-layers" data-zone={zone} aria-hidden="true"></div>

<style>
  .look-layers { position: absolute; inset: 0; z-index: 0; overflow: hidden; pointer-events: none; }
  .look-layers:empty { display: none; }
</style>
