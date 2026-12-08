<script>
    // A live avatar (MSG-AVA-1, docs/protocol/v2/avatars-live.md): the pose of a member follows the voice level that
    // the call already measures. The pose is chosen here, on this device, and nothing is sent for it.
    import { onDestroy } from 'svelte';
    import Avatar from '../ui/Avatar.svelte';
    import { liveAvatarsOn, avatarSets, ensureAvatarSets } from '../../stores/avatarlive.js';
    import { peerInfo } from '../../stores/call.store.js';
    import { accountOf } from '../../stores/callnodes.js';
    import { motionReduced, reducedMotionPreferred, reduceMotionPref } from '../../stores/feed.js';
    import { shownSet, isLive, pickSlot, poseGate, fadeMs } from '../../avatarlive.js';
    import { POSE_HOLD } from '../../avatarlive.js';

    /** the member as the call knows them (a device on protocol 2) and what the ordinary avatar needs */
    export let peer = '';
    export let name = '';
    export let src = '';
    export let size = 40;
    /** the call detector says the member speaks (the same gate that draws the ring) and the level of the voice, 0..1 */
    export let speaking = false;
    export let level = 0;
    /** a corner over a stream: a smaller picture, no ordinary avatar when there is no set */
    export let corner = false;

    $: group = ($peerInfo.chatId || '').startsWith('g:') ? $peerInfo.chatId.slice(2) : '';
    $: ensureAvatarSets(group);
    // the sets are stored under node IDs
    $: node = $accountOf(peer);
    $: set = shownSet($avatarSets[group]?.[node] || null, $liveAvatarsOn);
    $: reduced = motionReduced(reducedMotionPreferred(), $reduceMotionPref);
    $: fade = fadeMs(reduced);

    // the pose is held POSE_HOLD ms, so it never changes more than three times a second
    const gate = poseGate();
    let slot = 0;
    let timer;
    function settle() {
        clearTimeout(timer);
        const want = set && isLive(set) ? pickSlot(set, speaking, level) : 0;
        const now = performance.now();
        slot = gate.step(want, now);
        if (slot !== want) timer = setTimeout(settle, Math.max(0, POSE_HOLD - (now - gate.at)) + 5);
    }
    $: { set; speaking; level; settle(); }
    onDestroy(() => clearTimeout(timer));
</script>

{#if set}
    <div class="lavatar" class:corner style="width:{size}px;height:{size}px" role="img" aria-label={name} data-live={isLive(set) ? '1' : '0'}>
        {#each set.present as s (s)}
            <img src={set.poses[s]} alt="" draggable="false" class:on={s === slot} style="transition-duration:{fade}ms" />
        {/each}
    </div>
{:else if !corner}
    <Avatar id={node} {name} {src} {size} />
{/if}

<style>
    .lavatar { position: relative; flex-shrink: 0; user-select: none; pointer-events: none; }
    .lavatar.corner { filter: drop-shadow(0 1px 3px rgba(0, 0, 0, 0.5)); }
    /* the poses are stacked; only opacity changes, so a switch costs the compositor one layer */
    .lavatar img { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: contain; opacity: 0; transition-property: opacity; transition-timing-function: linear; }
    .lavatar img.on { opacity: 1; }
</style>
