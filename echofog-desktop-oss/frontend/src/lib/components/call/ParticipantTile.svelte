<script>
    import { createEventDispatcher, onDestroy } from 'svelte';
    import { callState, speakLevels } from '../../services/call.service.js';
    import { cameraKey } from '../../booth.js';
    import { smoothLevel, ringOf, gateRing, RING_HOLD } from '../../motion.js';
    import { callBus } from '../../callevents.js';
    import { callService } from '../../services/call.service.js';
    import { whisperers, roomSwitches } from '../../stores/call.store.js';
    import { HOLD_MS, pressMode, markerOf } from '../../whisper.js';
    import { tileHitMode } from '../../overlay.js';
    import { motionReduced, reducedMotionPreferred, reduceMotionPref } from '../../stores/feed.js';
    import { peerName, peerAvatar, colorFor } from '../../stores/peers.store.js';
    import { backdropOf } from '../../stores/backdrops.js';
    import LiveAvatar from './LiveAvatar.svelte';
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
    // the call names my own tile by the device id, which the address book does not know: it is "You"
    $: name = isSelf ? $t('chats.You') : $peerName(peer);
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
    onDestroy(() => { offThrow(); clearTimeout(hitTimer); clearTimeout(holdTimer); clearTimeout(pressTimer); if (started) callService.stopWhisper(); });

    // whisper: hold the avatar to whisper to this person; the core silences the room's microphone meanwhile
    // (vwhisper.md). A tap is not a whisper: the press must last HOLD_MS.
    $: marker = markerOf(peer, $callState.whisperTo, $whisperers);
    $: canPress = pressMode({ self: $callState.self, peer, canWhisper: true, muted: $callState.isMicMuted, deafened: $callState.isDeafened, switchOn: $roomSwitches.whisper }) === 'hold';
    let pressing = false;
    let started = false;
    let swallowClick = false;
    let pressTimer;
    function pressStart(e) {
        if (e.button !== 0 || !canPress) return;
        pressing = true;
        started = false;
        clearTimeout(pressTimer);
        pressTimer = setTimeout(async () => {
            if (!pressing) return;
            started = true;
            const note = await callService.startWhisper(peer);
            if (note) callService.notify(note);
            if (!pressing) callService.stopWhisper(); // released while the core was starting it
        }, HOLD_MS);
    }
    function pressEnd() {
        pressing = false;
        clearTimeout(pressTimer);
        if (!started) return;
        started = false;
        swallowClick = true; // the release of a long press is not a click on the tile
        setTimeout(() => { swallowClick = false; }, 300);
        callService.stopWhisper();
    }
    function onClickCapture(e) {
        if (!swallowClick) return;
        swallowClick = false;
        e.stopPropagation();
        e.preventDefault();
    }

    function openMenu(e) {
        const r = e.currentTarget.getBoundingClientRect();
        dispatch('menu', { peer, x: e.clientX || r.right - 8, y: e.clientY || r.top + 8 });
    }
</script>

<!-- svelte-ignore a11y-no-static-element-interactions a11y-click-events-have-key-events -->
<div
    class="vframe speak-ring tile"
    class:speaking
    class:strip
    class:hit
    class:still={stillHit}
    class:whisper-from={marker === 'from'}
    class:whisper-to={marker === 'to'}
    class:can-whisper={canPress}
    data-peer={peer}
    data-own-camera={isSelf && camera ? '' : undefined}
    data-stream={cameraKey(camera)}
    style="background:var(--tile);--ring-px:{ring.px}px;--ring-a:{ring.alpha}"
    title={strip ? name : canPress ? $t('call.whisper.hold', { name }) : undefined}
    bind:clientHeight={boxH}
    use:autohide
    on:contextmenu|preventDefault={openMenu}
    on:pointerdown={pressStart}
    on:pointerup={pressEnd}
    on:pointerleave={pressEnd}
    on:pointercancel={pressEnd}
    on:click|capture={onClickCapture}
>
    {#if camera && !strip}
        <VideoView stream={camera} fit="cover" mirror={isSelf} />
    {:else}
        {#if !strip}<TileBackdrop effect={$backdropOf(peer)} color={colorFor(peer)} {speaking} />{/if}
        <div class="absolute inset-0 flex items-center justify-center">
            <LiveAvatar {peer} {name} src={$peerAvatar(peer)} size={avatarSize} {speaking} level={$speakLevels[peer] ?? 0.5} />
        </div>
    {/if}

    {#if marker}
        <div class="whisper-tag" class:still={stillHit} role="status">
            <Icon name="volume" size={12} />
            <span>{marker === 'from' ? $t('call.whisper.from') : $t('call.whisper.to')}</span>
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
            on:pointerdown|stopPropagation={() => {}}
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
    /* a whisper: a label on the avatar and a quiet ring, still when motion is reduced; it never flashes */
    .whisper-tag { position: absolute; left: 8px; top: 8px; z-index: 2; display: inline-flex; align-items: center; gap: 4px; padding: 2px 8px;
        border-radius: var(--r-pill, 999px); font-size: var(--fs-xs); background: var(--accent); color: var(--accent-fg, #fff); }
    .tile.whisper-from, .tile.whisper-to { box-shadow: inset 0 0 0 2px var(--accent); }
    .tile.whisper-from:not(.still) { animation: whisper-breathe 2.4s ease-in-out infinite; }
    @keyframes whisper-breathe { 0%, 100% { box-shadow: inset 0 0 0 2px var(--accent); } 50% { box-shadow: inset 0 0 0 4px var(--accent); } }
    .tile.can-whisper { cursor: pointer; }
    @media (prefers-reduced-motion: reduce) {
        .tile.whisper-from { animation: none; }
    }
    @media (prefers-reduced-motion: reduce) {
        .tile.hit { animation: none; box-shadow: inset 0 0 0 3px var(--accent); }
    }
</style>
