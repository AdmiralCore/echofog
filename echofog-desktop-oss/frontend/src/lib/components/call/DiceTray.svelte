<script>
    // Fair dice and a coin in a call (MSG-DICE-1, docs/protocol/v2/dice.md §14). The node does the roll and the
    // check; this layer only draws what it is told: a card per roll (at most two), the result once, with the mark
    // "Verified" in words, or "Not counted" and why. Under reduced motion (the system's or the user's own) the
    // result appears at once with the still face.
    import { onDestroy } from 'svelte';
    import { diceRolls, clearDice } from '../../stores/call.store.js';
    import { peerName, selfId } from '../../stores/peers.store.js';
    import { dieKey, coinFaceKey, reasonKey, rollFrames, rollStill, stillFace, ROLL_MS } from '../../dice.js';
    import { reducedMotionPreferred, reduceMotionPref } from '../../stores/feed.js';
    import { t } from '../../i18n/index.js';

    $: still = rollStill(reducedMotionPreferred(), $reduceMotionPref);
    const FRAME_MS = 300; // a number changes at most about three times a second: no flicker

    // which results are still "rolling": the numbers a die runs through before it shows the end
    let shown = {}; // roll -> number on the face now (0: not drawn yet)
    const timers = new Map();
    $: for (const c of $diceRolls) if (c.phase === 'result') start(c);
    function start(c) {
        if (c.roll in shown || timers.has(c.roll)) return;
        if (still || c.sides === 2) { shown = { ...shown, [c.roll]: c.value }; return; }
        const frames = rollFrames(c.sides, c.value, Math.max(2, Math.round(ROLL_MS / FRAME_MS)));
        let i = 0;
        shown = { ...shown, [c.roll]: frames[0] };
        const tick = setInterval(() => {
            i++;
            shown = { ...shown, [c.roll]: frames[Math.min(i, frames.length - 1)] };
            if (i >= frames.length - 1) { clearInterval(tick); timers.delete(c.roll); }
        }, FRAME_MS);
        timers.set(c.roll, tick);
    }
    // forget the face of a roll that is gone
    $: for (const k of Object.keys(shown)) if (!$diceRolls.some((c) => c.roll === k)) forget(k);
    function forget(k) {
        clearInterval(timers.get(k));
        timers.delete(k);
        const { [k]: _gone, ...rest } = shown;
        shown = rest;
    }
    onDestroy(() => timers.forEach(clearInterval));

    const names = (ids) => ids.map((id) => $peerName(id)).join(', ');
    function title(c) {
        return c.sides === 2 ? $t('dice.coin') : `${$t(dieKey(c.sides))} d${c.sides}`;
    }
    function face(c) {
        if (c.phase !== 'result') return '';
        const f = stillFace(c.sides, c.value);
        if (f.kind === 'coin') return $t(coinFaceKey(c.value));
        return String(shown[c.roll] || f.n);
    }
    $: left = (c) => c.phase === 'result' && c.parts.length > 0 && $selfId && !c.parts.includes($selfId);
</script>

{#if $diceRolls.length}
    <div class="dice-tray" role="region" aria-label={$t('dice.title')}>
        {#each $diceRolls as c (c.roll)}
            <article class="dice-card" class:void={c.phase === 'void'} class:still>
                <header>
                    <strong>{title(c)}</strong>
                    {#if c.reroll > 0 && c.phase === 'result'}<span class="chip">{$t('dice.reroll', { n: c.reroll })}</span>{/if}
                    <button class="x" type="button" aria-label={$t('dice.close')} on:click={() => clearDice(c.roll)}>×</button>
                </header>

                {#if c.phase === 'result'}
                    <div class="face" class:coin={c.sides === 2} aria-live="polite" aria-label={$t('dice.result')}>{face(c)}</div>
                    {#if c.verified}
                        <p class="mark ok" title={$t('dice.verified.hint')}><span aria-hidden="true">✓</span> {$t('dice.verified')}</p>
                    {:else}
                        <p class="mark warn" title={$t('dice.uncheckable.hint')}><span aria-hidden="true">!</span> {$t('dice.uncheckable')}</p>
                    {/if}
                    {#if c.parts.length}<p class="small">{$t('dice.took', { names: names(c.parts) })}</p>{/if}
                    {#if left(c)}<p class="small">{$t('dice.leftOut')}</p>{/if}
                    {#if c.note}<p class="small">{$t('dice.lateview')}</p>{/if}
                {:else if c.phase === 'void'}
                    <p class="mark warn"><span aria-hidden="true">!</span> {$t('dice.void')}</p>
                    <p class="small">{$t(reasonKey(c.reason))}</p>
                    {#if c.atFault.length}<p class="small">{$t('dice.atFault', { names: names(c.atFault) })}</p>{/if}
                    {#if c.reroll > 0}<p class="small">{$t('dice.reroll', { n: c.reroll })}</p>{/if}
                {:else if c.phase === 'uncheckable'}
                    <p class="mark warn"><span aria-hidden="true">!</span> {$t('dice.uncheckable')}</p>
                    <p class="small">{$t('dice.uncheckable.hint')}</p>
                {:else}
                    <p class="rolling">{$t('dice.rolling')}</p>
                    <p class="small">{$t('dice.under')}</p>
                    {#if c.opener}<p class="small">{$t('dice.by', { name: $peerName(c.opener) })}</p>{/if}
                {/if}
            </article>
        {/each}
    </div>
{/if}

<style>
    .dice-tray {
        position: absolute; left: 50%; bottom: 76px; transform: translateX(-50%); z-index: 45;
        display: flex; gap: 10px; align-items: flex-end; max-width: 92%;
    }
    .dice-card {
        min-width: 168px; max-width: 260px; padding: 10px 12px; border-radius: 14px;
        background: var(--surface, rgba(24, 24, 28, 0.92)); color: var(--text); border: 1px solid var(--border, rgba(255, 255, 255, 0.12));
        box-shadow: 0 8px 24px rgba(0, 0, 0, 0.35);
        animation: dice-in var(--dur-slow, 280ms) var(--ease-out, ease-out) both;
    }
    .dice-card.still { animation: none; }
    .dice-card header { display: flex; align-items: center; gap: 8px; }
    .dice-card header strong { font-size: 13px; }
    .chip { font-size: 11px; padding: 1px 6px; border-radius: 8px; background: var(--chip, rgba(255, 255, 255, 0.1)); }
    .x { margin-left: auto; width: 22px; height: 22px; border-radius: 50%; line-height: 1; color: var(--muted); }
    .x:hover { color: var(--text); }
    .face { font-size: 44px; font-weight: 700; line-height: 1.15; text-align: center; font-variant-numeric: tabular-nums; margin: 4px 0; }
    .face.coin { font-size: 28px; }
    .mark { font-size: 13px; font-weight: 600; margin: 2px 0; }
    .mark.ok { color: var(--ok-fg, #3ecf8e); }
    .mark.warn { color: var(--warn-fg, #f0b429); }
    .rolling { font-size: 14px; font-weight: 600; margin: 6px 0 2px; }
    .small { font-size: 12px; color: var(--muted); margin: 2px 0; overflow-wrap: anywhere; }
    @keyframes dice-in {
        from { opacity: 0; transform: translateY(8px) scale(0.97); }
        to { opacity: 1; transform: none; }
    }
    @media (prefers-reduced-motion: reduce) {
        .dice-card { animation: none; }
    }
</style>
