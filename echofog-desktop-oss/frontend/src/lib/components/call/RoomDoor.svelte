<script>
    import { onMount, onDestroy } from 'svelte';
    import Avatar from '../ui/Avatar.svelte';
    import { t } from '../../i18n/index.js';
    import { peerName, peerAvatar } from '../../stores/peers.store.js';
    import { reduceMotionPref } from '../../stores/feed.js';
    import { roomDoor, admitDoorKnock, dismissDoorKnock, knockDoorAgain, closeRoomDoor } from '../../stores/call.store.js';
    import { doorOutside, knockWaitLeft, DOOR_LIMIT } from '../../door.js';

    /** The door of a voice room (MSG-KNOCK-1): a knocker waits outside it; an opener (the starter or
     *  a moderator) sees who knocks and either lets them in or says "not now" on this screen only. */
    let now = Date.now();
    let tick = null;

    $: d = $roomDoor;
    $: outside = doorOutside(d);
    $: pending = ((d && d.pending) || []).slice(-DOOR_LIMIT);
    $: wait = knockWaitLeft(d, now);

    onMount(() => {
        tick = setInterval(() => (now = Date.now()), 1000);
    });
    onDestroy(() => clearInterval(tick));
</script>

{#if outside}
    <div class="door-back" class:still={$reduceMotionPref} role="dialog" aria-label={$t('call.knock.door')}>
        <div class="door" class:open={d.status === 'admitted'} aria-hidden="true">
            <span class="leaf"></span>
            <span class="knob"></span>
            {#if d.status === 'waiting'}<span class="tuk">{$t('call.knock.tuk')}</span>{/if}
        </div>
        <h3>{$t('call.knock.door')}</h3>
        <p class="hint" aria-live="polite">
            {#if d.status === 'waiting'}{$t('call.knock.waiting')}
            {:else if d.status === 'admitted'}{$t('call.knock.admitted')}
            {:else}{$t('call.knock.noAnswer')}{/if}
        </p>
        {#if d.status !== 'admitted'}
            <button class="primary" on:click={knockDoorAgain} disabled={wait > 0 || d.status === 'waiting'}>
                {wait > 0 ? $t('call.knock.retry', { n: wait }) : $t('call.knock.again')}
            </button>
            <button class="ghost" on:click={closeRoomDoor}>{$t('common.close')}</button>
        {/if}
    </div>
{:else if pending.length}
    <div class="door-panel" role="region" aria-label={$t('call.knock.inside', { n: pending.length })}>
        {#if d && d.full}<p class="hint" role="status">{$t('call.knock.full')}</p>{/if}
        {#each pending as k (k.node)}
            <div class="knock">
                <Avatar id={k.node} name={$peerName(k.node)} src={$peerAvatar(k.node)} size={38} />
                <span class="who">{$peerName(k.node) || String(k.node).slice(0, 12)}</span>
                <div class="acts">
                    <button class="primary" on:click={() => admitDoorKnock(k.node)}>{$t('call.knock.admit')}</button>
                    <button class="ghost" on:click={() => dismissDoorKnock(k.node)}>{$t('call.knock.later')}</button>
                </div>
            </div>
        {/each}
    </div>
{/if}

<style>
    .door-back {
        position: absolute; inset: 0; z-index: 12; display: flex; flex-direction: column;
        align-items: center; justify-content: center; gap: 10px; padding: 24px;
        background: color-mix(in srgb, var(--surface-0, #111) 82%, transparent);
        backdrop-filter: blur(6px);
    }
    .door {
        position: relative; width: 132px; height: 190px; border-radius: 8px 8px 2px 2px;
        background: linear-gradient(180deg, var(--surface-3, #2a2a2a), var(--surface-2, #1c1c1c));
        border: 1px solid var(--border, #333); box-shadow: 0 16px 40px rgba(0, 0, 0, 0.45);
        animation: door-rock 1400ms var(--ease, ease) 2; /* two slow rocks: far below three flashes a second */
    }
    .door.open { animation: none; background: linear-gradient(180deg, var(--ok, #2f9e6e), var(--surface-2, #1c1c1c)); }
    .door .leaf {
        position: absolute; inset: 10px; border-radius: 6px; border: 1px solid var(--border, #333);
        background: repeating-linear-gradient(0deg, transparent 0 27px, color-mix(in srgb, var(--border, #333) 60%, transparent) 27px 28px);
    }
    .door .knob { position: absolute; right: 16px; top: 50%; width: 10px; height: 10px; border-radius: 50%; background: var(--text-2, #aaa); }
    .door .tuk {
        position: absolute; left: 50%; top: -30px; transform: translateX(-50%);
        font-weight: 700; letter-spacing: 0.06em; color: var(--text-1, #eee); white-space: nowrap;
        animation: tuk-pulse 1400ms var(--ease, ease) 2;
    }
    .door-back h3 { margin: 4px 0 0; font-size: var(--fs-lg, 18px); }
    .hint { color: var(--text-2, #aaa); text-align: center; max-width: 380px; margin: 0; }
    .door-back .primary { min-width: 150px; justify-content: center; }
    .primary:disabled { opacity: 0.55; cursor: default; }
    .ghost { background: transparent; color: var(--text-2, #aaa); border: 1px solid var(--border, #333); }
    .primary { background: var(--ok, #2f9e6e); color: #fff; border: 1px solid transparent; }
    .door-back button, .door-panel button { border-radius: 8px; padding: 7px 12px; font: inherit; cursor: pointer; }
    .door-back.still .door, .door-back.still .door .tuk { animation: none; }

    .door-panel {
        position: absolute; right: 12px; bottom: 12px; z-index: 8; display: flex;
        flex-direction: column; align-items: flex-end; gap: 6px; max-height: 70%; overflow-y: auto;
    }
    .knock {
        display: flex; gap: 8px; align-items: center; padding: 8px 10px;
        background: var(--surface-2, #1c1c1c); border: 1px solid var(--border, #333); border-radius: 10px;
        box-shadow: 0 10px 26px rgba(0, 0, 0, 0.35);
    }
    .knock .who { max-width: 140px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .knock .acts { display: flex; gap: 6px; }

    @keyframes door-rock {
        0%, 100% { transform: rotate(0deg); }
        20% { transform: rotate(-1.2deg); }
        40% { transform: rotate(1deg); }
        60% { transform: rotate(-0.6deg); }
    }
    @keyframes tuk-pulse {
        0%, 100% { opacity: 1; transform: translateX(-50%) scale(1); }
        50% { opacity: 0.65; transform: translateX(-50%) scale(1.06); }
    }
    @media (prefers-reduced-motion: reduce) {
        .door, .door .tuk { animation: none; }
    }
</style>
