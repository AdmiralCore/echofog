<script>
    /**
     * An icon that is crossed out while it is off (a microphone, headphones, a camera): the icon stays and a line is drawn
     * across it (stroke-dashoffset), instead of one icon being swapped for another. Where nothing may move, the line is there at once.
     */
    import Icon from '../ui/Icon.svelte';

    export let name;
    export let off = false;
    export let size = 18;
    export let stroke = 1.5;
</script>

<span class="ti" style="width:{size}px;height:{size}px">
    <Icon {name} {size} {stroke} />
    <svg class="slash" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width={stroke} stroke-linecap="round" aria-hidden="true">
        <line x1="4" y1="4" x2="20" y2="20" pathLength="1" stroke-dasharray="1" stroke-dashoffset={off ? 0 : 1} />
    </svg>
</span>

<style>
    .ti { position: relative; display: inline-flex; flex: none; }
    .slash { position: absolute; inset: 0; }
    /* motion-1c */
    .slash line { transition: stroke-dashoffset var(--dur-fast) var(--ease-out); }
    /* /motion-1c */
</style>
