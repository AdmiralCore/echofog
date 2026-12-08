<script>
    // The stage of a voice room's call (STAGE-UI-1): who is on it, who listens, the hands, the host's give and take. The node is the
    // judge of who is heard; this only shows what it says. Under reduced motion nothing moves: the note appears and goes.
    import { fade } from 'svelte/transition';
    import { callState, callService } from '../../services/call.service.js';
    import { peerName, peerAvatar } from '../../stores/peers.store.js';
    import { peerInfo } from '../../stores/call.store.js';
    import { stageView, handUp, stageNote, raiseHand, giveWord, takeWord, setStage, removeMember } from '../../stores/stage.store.js';
    import { splitRoom, handQueue, withoutList, myStanding, stageOn, suggestStage, MAX_LISTENER_FACES } from '../../stage.js';
    import { motionReduced, reducedMotionPreferred, reduceMotionPref } from '../../stores/feed.js';
    import { DUR } from '../../motion.js';
    import Avatar from '../ui/Avatar.svelte';
    import Badge from '../ui/Badge.svelte';
    import Button from '../ui/Button.svelte';
    import Icon from '../ui/Icon.svelte';
    import './call-icons.js';
    import { t } from '../../i18n/index.js';

    /** the people of the call (call peers), as the call screen lists them */
    export let members = [];

    $: v = $stageView;
    $: on = stageOn(v);
    $: standing = myStanding(v);
    $: isRoom = !!$peerInfo.room;
    $: split = splitRoom(members, v);
    $: faces = split.listeners.slice(0, MAX_LISTENER_FACES);
    $: hidden = split.listeners.length - faces.length;
    $: hands = handQueue(v, members);
    $: handOf = new Set(hands.map((h) => h.peer));
    $: without = withoutList(v, members);
    $: onStage = on && v.host ? split.speakers.filter((p) => !(v.hosts || []).some((h) => (h.devices || []).includes(p))) : [];
    $: still = motionReduced(reducedMotionPreferred(), $reduceMotionPref);
    $: dur = still ? 0 : DUR('--dur-fast');

    let busy = false;
    async function run(fn) {
        if (busy) return;
        busy = true;
        const note = await fn();
        busy = false;
        if (note) callService.notify(note);
    }
</script>

{#if v && isRoom && $callState.inCall && (on || v.host)}
    <section class="stage-panel shrink-0" aria-label={$t('call.stage.mode')}>
        <div class="row head">
            <span class="mode"><Icon name="volume" size={15} /><strong>{$t('call.stage.mode')}</strong></span>
            {#if on}
                <Badge variant={standing === 'listener' || standing === 'waiting' ? 'neutral' : 'accent'} size="sm">
                    {#if standing === 'host'}{$t('call.stage.youHost')}{:else if standing === 'speaker'}{$t('call.stage.speaker')}{:else if standing === 'waiting'}{$t('call.stage.waiting')}{:else}{$t('call.stage.listener')}{/if}
                </Badge>
            {/if}
            <span class="grow"></span>
            {#if on && !v.host && standing === 'listener'}
                <Button size="sm" variant={$handUp ? 'primary' : 'secondary'} icon="hand" pressed={$handUp} disabled={busy} on:click={() => run(() => raiseHand(!$handUp))}>
                    {$handUp ? $t('call.stage.lowerHand') : $t('call.stage.raiseHand')}
                </Button>
            {/if}
            {#if v.host}
                <Button size="sm" variant={on ? 'secondary' : 'primary'} disabled={busy} on:click={() => run(() => setStage(!on))}>
                    {on ? $t('call.stage.off') : $t('call.stage.on')}
                </Button>
            {/if}
        </div>

        {#if suggestStage(v, members)}<p class="line">{$t('call.stage.suggest')}</p>{/if}
        {#if v.unsigned && on}<p class="warn" role="status">{$t('call.stage.coordinatorUnsigned')}</p>{/if}
        {#if $handUp && on && !v.host}<p class="line" role="status">{$t('call.stage.handUp')}</p>{/if}
        {#if $stageNote}<p class="line note" role="status" transition:fade={{ duration: dur }}>{$stageNote}</p>{/if}

        {#if on}
            {#if v.host}
                <div class="row">
                    <span class="label">{$t('call.stage.hands', { count: hands.length })}</span>
                    {#if hands.length === 0}<span class="muted">{$t('call.stage.handsEmpty')}</span>{/if}
                    {#each hands as h (h.peer)}
                        <span class="chip">
                            <Avatar id={h.peer} name={$peerName(h.peer)} src={$peerAvatar(h.peer)} size={22} />
                            <span class="nm">{$peerName(h.peer)}</span>
                            <Button size="sm" variant="primary" disabled={busy} on:click={() => run(() => giveWord(h.peer))}>{$t('call.stage.give')}</Button>
                        </span>
                    {/each}
                </div>
                {#if onStage.length}
                    <div class="row">
                        <span class="label">{$t('call.stage.speakers')}</span>
                        {#each onStage as p (p)}
                            <span class="chip">
                                <Avatar id={p} name={$peerName(p)} src={$peerAvatar(p)} size={22} />
                                <span class="nm">{$peerName(p)}</span>
                                <Button size="sm" variant="ghost" disabled={busy} on:click={() => run(() => takeWord(p))}>{$t('call.stage.take')}</Button>
                            </span>
                        {/each}
                    </div>
                {/if}
                {#if without.length}
                    <div class="row without">
                        <span class="label">{$t('call.stage.without', { names: '' }).trim()}</span>
                        {#each without as w (w.peer)}
                            <span class="chip">
                                <span class="nm">{$peerName(w.peer)}</span>
                                <Button size="sm" variant="danger" on:click={() => removeMember(w.peer)}>{$t('call.stage.remove')}</Button>
                            </span>
                        {/each}
                        <span class="muted small">{$t('call.stage.withoutHint')}</span>
                    </div>
                {/if}
            {/if}
            <div class="row">
                <span class="label">{$t('call.stage.listeners', { count: split.listeners.length })}</span>
                <span class="faces">
                    {#each faces as p (p)}
                        <span class="face" title={$peerName(p)}>
                            <Avatar id={p} name={$peerName(p)} src={$peerAvatar(p)} size={26} />
                            {#if handOf.has(p)}<span class="hd" role="img" aria-label={$t('call.stage.raiseHand')}><Icon name="hand" size={11} stroke={2} /></span>{/if}
                        </span>
                    {/each}
                    {#if hidden > 0}<span class="muted small">{$t('call.stage.more', { count: hidden })}</span>{/if}
                </span>
            </div>
        {/if}
    </section>
{/if}

<style>
    .stage-panel {
        display: flex; flex-direction: column; gap: 6px; padding: 8px 16px;
        border-bottom: 1px solid var(--border); background: var(--surface-2); font-size: var(--fs-sm); color: var(--text);
    }
    .row { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; min-width: 0; }
    .head { min-height: 28px; }
    .grow { flex: 1; }
    .mode { display: inline-flex; align-items: center; gap: 6px; }
    .label { color: var(--muted); }
    .muted { color: var(--faint); }
    .small { font-size: var(--fs-xs); }
    .chip { display: inline-flex; align-items: center; gap: 6px; padding: 2px 4px 2px 6px; border-radius: var(--r-md); background: var(--surface-3); }
    .nm { max-width: 14ch; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .faces { display: inline-flex; align-items: center; gap: 4px; flex-wrap: wrap; min-width: 0; }
    .face { position: relative; display: inline-flex; }
    .hd { position: absolute; right: -3px; bottom: -3px; display: grid; place-items: center; width: 15px; height: 15px; border-radius: 50%; background: var(--accent); color: #fff; }
    .line { margin: 0; color: var(--muted); }
    .note { color: var(--accent-fg); }
    .warn { margin: 0; color: var(--warn-fg); }
    .without .label { color: var(--warn-fg); }
</style>
