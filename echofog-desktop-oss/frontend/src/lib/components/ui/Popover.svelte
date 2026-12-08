<script>
    /**
     * A menu that opens above (or below) an anchor element. It lives in <body>, above everything,
     * so no parent clips it or covers it, and its height follows the room there is: it scrolls.
     */
    import { backLayer } from '../../back.js';
    import { onMount, onDestroy, createEventDispatcher, tick } from 'svelte';
    import { originOf } from '../../motion.js';
    import { placeAt } from '../../menupos.js';

    export let anchor; // element the menu belongs to
    export let width = 300;
    export let label = '';
    // a context menu opens at the click point ({x, y}) and stays inside the window (menupos.js)
    export let point = null;

    const dispatch = createEventDispatcher();
    let el;
    let style = 'visibility:hidden';
    let placed = false;

    function portal(node) {
        document.body.appendChild(node);
        return { destroy: () => node.remove() };
    }

    async function place() {
        await tick();
        if (!el) return;
        if (point) {
            const w = Math.min(width, window.innerWidth - 16);
            const p = placeAt(point, { w, h: el.offsetHeight }, { w: window.innerWidth, h: window.innerHeight });
            const at = { left: point.x, top: point.y, right: point.x, bottom: point.y, width: 0, height: 0 };
            style = `left:${p.left}px;top:${p.top}px;width:${p.width}px;max-height:${p.maxHeight}px;--origin:${originOf(at, { left: p.left, top: p.top })}`;
            placed = true;
            return;
        }
        if (!anchor) return;
        const a = anchor.getBoundingClientRect();
        const vw = window.innerWidth;
        const vh = window.innerHeight;
        const gap = 10;
        const w = Math.min(width, vw - 16);
        const left = Math.max(8, Math.min(a.left + a.width / 2 - w / 2, vw - w - 8));
        const above = a.top - gap - 8;
        const below = vh - a.bottom - gap - 8;
        if (above >= 220 || above >= below) {
            style = `left:${left}px;bottom:${vh - a.top + gap}px;width:${w}px;max-height:${Math.max(160, above)}px;--origin:${originOf(a, { left, top: a.top - gap - Math.min(el.offsetHeight, Math.max(160, above)) })}`;
        } else {
            style = `left:${left}px;top:${a.bottom + gap}px;width:${w}px;max-height:${Math.max(160, below)}px;--origin:${originOf(a, { left, top: a.bottom + gap })}`;
        }
        placed = true;
    }

    const close = () => dispatch('close');
    const onKey = (e) => e.key === 'Escape' && close();

    onMount(() => {
        place();
        window.addEventListener('resize', place);
    });
    onDestroy(() => window.removeEventListener('resize', place));

    const back = backLayer(close);
    back.set(true);
    onDestroy(back.destroy);
</script>

<svelte:window on:keydown={onKey} />

<div use:portal class="pop-layer">
    <!-- svelte-ignore a11y-click-events-have-key-events a11y-no-static-element-interactions -->
    <div class="pop-backdrop" on:click={close}></div>
    <div class="pop" class:placed bind:this={el} {style} role="dialog" aria-label={label}>
        <slot />
    </div>
</div>

<style>
    .pop-layer {
        position: fixed;
        inset: 0;
        z-index: var(--z-menu);
        pointer-events: none;
    }
    .pop-backdrop {
        position: absolute;
        inset: 0;
        pointer-events: auto;
    }
    .pop {
        position: fixed;
        pointer-events: auto;
        overflow-y: auto;
        overscroll-behavior: contain;
        padding: 6px;
        border-radius: var(--r-xl);
        background: var(--surface-1);
        border: 1px solid var(--border-strong);
        box-shadow: var(--shadow-lg);
        color: var(--text);
        font-size: var(--fs-md);
    }
    /* motion-1b */
    .pop.placed { transform-origin: var(--origin, 50% 100%); animation: pop-in var(--dur) var(--ease-out) both; }
    :global([data-motion="moderate"]) .pop { --pop-from: 1; }
    @keyframes pop-in { from { opacity: 0; transform: scale(var(--pop-from, 0.96)); } }
    /* /motion-1b */
</style>
