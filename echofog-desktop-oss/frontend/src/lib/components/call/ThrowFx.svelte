<script>
    // Throws at the speaker (MSG-FUN-7): a projectile flies from this screen's side to the avatar of
    // the peer it was thrown at. The node sends the throw to everybody in the call; this layer only
    // draws what arrived (and what this screen threw itself).
    import { callThrows } from '../../stores/call.store.js';

    const EMOJI = { tomato: '🍅', heart: '❣️', confetti: '🎉', slipper: '🥿' };
    let root;

    function esc(s) {
        return window.CSS?.escape ? CSS.escape(String(s)) : String(s).replace(/["\\]/g, '');
    }

    // Where the projectile starts (bottom-left of the stage) and where the target tile is. Measured
    // when it is drawn; a target that has no tile on this screen (a stale throw) lands in the centre.
    function flight(t) {
        const box = root?.getBoundingClientRect();
        if (!box) return '';
        const tile = root.querySelector(`[data-peer="${esc(t.target)}"]`);
        const r = tile?.getBoundingClientRect();
        const x0 = Math.round(box.width * 0.06);
        const y0 = Math.round(box.height * 0.9);
        const x1 = r ? Math.round(r.left - box.left + r.width / 2) : Math.round(box.width / 2);
        const y1 = r ? Math.round(r.top - box.top + r.height / 2) : Math.round(box.height / 2);
        return `--x0:${x0}px;--y0:${y0}px;--x1:${x1}px;--y1:${y1}px;`;
    }
</script>

<div bind:this={root} class="throw-layer" aria-hidden="true">
    {#each $callThrows as t (t.id)}
        <span class="throw-proj" style={flight(t)}>{EMOJI[t.kind] || '•'}</span>
    {/each}
</div>

<style>
    .throw-layer { position: absolute; inset: 0; overflow: hidden; pointer-events: none; z-index: 40; }
    .throw-proj {
        position: absolute; left: 0; top: 0; font-size: 32px; line-height: 1;
        filter: drop-shadow(0 4px 6px rgba(0, 0, 0, 0.35));
        animation: throw-fly 1.25s cubic-bezier(0.2, 0.7, 0.3, 1) forwards;
    }
    @keyframes throw-fly {
        0% { transform: translate(var(--x0), var(--y0)) rotate(-25deg) scale(0.7); opacity: 0; }
        12% { opacity: 1; }
        100% { transform: translate(var(--x1), var(--y1)) rotate(210deg) scale(1.1); opacity: 0; }
    }
    /* the system setting "reduce motion": no flight, the tile still reacts */
    @media (prefers-reduced-motion: reduce) {
        .throw-proj { animation: none; opacity: 0; }
    }
</style>
