<script>
    import { createEventDispatcher, onDestroy } from 'svelte';
    import { callState, speakLevels } from '../../services/call.service.js';
    import { smoothLevel, ringOf, gateRing, RING_HOLD } from '../../motion.js';
    import { callBus } from '../../callevents.js';
    import { tileHitMode } from '../../overlay.js';
    import { motionReduced, reducedMotionPreferred, reduceMotionPref } from '../../stores/feed.js';
    import { peerName, peerAvatar, colorFor } from '../../stores/peers.store.js';
    import { backdropOf } from '../../stores/backdrops.js';
    import Avatar from '../ui/Avatar.svelte';
    import Icon from '../ui/Icon.svelte';
    import VideoView from './VideoView.svelte';
    import TileBackdrop from './TileBackdrop.svelte';
    import { autohide } from './autohide.js';
    import './call-ui.css';
    import { t } from '../../i18n/index.js';

    export let peer;
    /** camera stream of this person, if any */
    export let camera = null;
    export let compact = false;
    /** a narrow strip: the face only, the name in the tooltip */
    export let strip = false;

    const dispatch = createEventDispatcher();
    let boxH = 0;
    // the avatar shrinks with the tile so it never runs under the name label
    $: avatarSize = Math.round(Math.max(28, Math.min(strip ? 36 : compact ? 44 : 72, boxH * 0.4 || 84)));

    $: isSelf = peer === $callState.self;
    $: voice = !!$callState.speaking[peer];
    // the ring follows the voice: its thickness and brightness come from the smoothed level, and it never flashes
    // more than three times a second (motion.js: smoothLevel, ringOf, gateRing)
    let gate = { on: false, at: -1e9 };
    let lvl = 0;
    let lastAt = 0;
    let holdTimer;
    function settle() {
        clearTimeout(holdTimer);
        const now = performance.now();
        lvl = smoothLevel(lvl, voice ? $speakLevels[peer] ?? 0.5 : 0, lastAt ? now - lastAt : 1e6);
        lastAt = now;
        gate = gateRing(gate, voice, now);
        if (gate.on !== voice) holdTimer = setTimeout(settle, RING_HOLD - (now - gate.at) + 5);
    }
    $: { voice; $speakLevels[peer]; settle(); }
    $: speaking = gate.on;
    $: ring = ringOf(lvl);
    $: micOff = isSelf && $callState.isMicMuted;
    $: deaf = isSelf && $callState.isDeafened;
    $: localMuted = !!$callState.localMuted[peer];
    $: name = $peerName(peer);
    $: isCoordinator = peer === $callState.coordinator;
    // the avatar reacts to a projectile that lands on it; the throw layer draws the flight
    let hit = false;
    $: stillHit = tileHitMode(reducedMotionPreferred(), $reduceMotionPref) === 'ring';
    let hitTimer;
    const offThrow = callBus.on('throw', (e) => {
        if (e.target !== peer) return;
        hit = true;
        clearTimeout(hitTimer);
        hitTimer = setTimeout(() => { hit = false; }, 600);
    });
    onDestroy(() => { offThrow(); clearTimeout(hitTimer); clearTimeout(holdTimer); });

    function openMenu(e) {
        const r = e.currentTarget.getBoundingClientRect();
        dispatch('menu', { peer, x: e.clientX || r.right - 8, y: e.clientY || r.top + 8 });
    }
</script>

<!-- svelte-ignore a11y-no-static-element-interactions -->
<div
    class="vframe speak-ring tile"
    class:speaking
    class:strip
    class:hit
    class:still={stillHit}
    data-peer={peer}
    style="background:var(--tile);--ring-px:{ring.px}px;--ring-a:{ring.alpha}"
    title={strip ? name : undefined}
    bind:clientHeight={boxH}
    use:autohide
    on:contextmenu|preventDefault={openMenu}
>
    {#if camera && !strip}
        <VideoView stream={camera} fit="cover" mirror={isSelf} />
    {:else}
        {#if !strip}<TileBackdrop effect={$backdropOf(peer)} color={colorFor(peer)} {speaking} />{/if}
        <div class="absolute inset-0 flex items-center justify-center">
            <Avatar id={peer} {name} src={$peerAvatar(peer)} size={avatarSize} />
        </div>
    {/if}

    {#if !strip}
        <div class="absolute left-2 bottom-2 max-w-[calc(100%-16px)] vtag" style="height:22px;font-size:var(--fs-xs)">
            {#if deaf}
                <Icon name="headphonesOff" size={13} className="text-[color:var(--danger-fg)]" />
            {:else if micOff}
                <Icon name="micOff" size={13} className="text-[color:var(--danger-fg)]" />
            {:else if localMuted}
                <Icon name="volumeOff" size={13} className="text-[color:var(--warn-fg)]" />
            {/if}
            <span class="truncate">{name}</span>
            {#if isCoordinator && !compact}
                <span class="host" title={$t('call.hostTitle')}>{$t('call.host')}</span>
            {/if}
        </div>

        <button
            class="vbtn ov absolute right-2 top-2"
            title={$t('call.more')}
            aria-label={$t('call.moreFor', { name })}
            on:click|stopPropagation={openMenu}
        >
            <Icon name="more" size={16} />
        </button>
    {:else if micOff || deaf}
        <span class="absolute right-0.5 bottom-0.5 rounded-full p-0.5" style="background:var(--surface-3);color:var(--danger-fg)">
            <Icon name={deaf ? 'headphonesOff' : 'micOff'} size={11} />
        </span>
    {/if}
</div>

<style>
    .host { font-size: 10px; font-weight: var(--fw-bold); text-transform: uppercase; letter-spacing: 0.05em; color: rgba(255, 255, 255, 0.6); }
    .strip { border-radius: var(--r-md); }
    /* an avatar that was hit by a throw: a short shake, no colour change */
    .tile.hit { animation: tile-hit 0.5s ease-in-out; }
    @keyframes tile-hit {
        0%, 100% { transform: translateX(0) rotate(0); }
        20% { transform: translateX(-5px) rotate(-1.2deg); }
        45% { transform: translateX(5px) rotate(1.2deg); }
        70% { transform: translateX(-3px) rotate(-0.6deg); }
    }
    /* reduced motion (the system's, or the user's own .still): no shake; a ring says where it landed */
    .tile.hit.still { animation: none; box-shadow: inset 0 0 0 3px var(--accent); }
    @media (prefers-reduced-motion: reduce) {
        .tile.hit { animation: none; box-shadow: inset 0 0 0 3px var(--accent); }
    }
</style>
