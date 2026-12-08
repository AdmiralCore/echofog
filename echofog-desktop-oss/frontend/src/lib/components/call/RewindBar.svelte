<script>
    /**
     * The bar of a watched stream's main picture: LIVE, how far back it is, the real window, −10 s and −30 s,
     * a way back to live in one press, and the clip. The arrow keys go back and forward by 10 s while this tile
     * is the main picture. The core keeps the buffer and says where going back really landed; where there is no
     * buffer (a phone) the bar is not drawn. Nothing here waits for an animation: a press acts at once.
     */
    import { onDestroy, onMount } from 'svelte';
    import { t } from '../../i18n/index.js';
    import { reduced, DUR } from '../../motion.js';
    import { rewindStatus, refreshStatus, seek, goLive, clipNote } from '../../stores/rewind.js';
    import { peerName } from '../../stores/peers.store.js';
    import { barModel, keyDelta, noteText, STEPS } from '../../rewind.js';
    import Icon from '../ui/Icon.svelte';
    import ClipDialog from './ClipDialog.svelte';

    export let streamId = '';
    export let focused = false;

    let clipOpen = false;
    let said = ''; // what the last press tells: the window was short, or going back starts from a key picture
    let timer;

    $: st = $rewindStatus[streamId] || { supported: false };
    $: m = barModel(st, $t);
    $: note = $clipNote && $clipNote.stream === streamId ? $clipNote : null;

    onMount(() => {
        refreshStatus(streamId);
        // the status is asked again about twice a second while the bar is on screen
        timer = setInterval(() => refreshStatus(streamId), DUR('--dur-slow') * 2);
    });
    onDestroy(() => clearInterval(timer));

    async function go(delta) {
        const r = await seek(streamId, delta);
        said = r.kind === 'back' ? (r.short ? $t('rewind.short') : $t('rewind.snap')) : '';
    }

    async function live() {
        said = '';
        await goLive(streamId);
    }

    function onKey(e) {
        const d = keyDelta(e, focused);
        if (!d) return;
        e.preventDefault();
        go(d);
    }
</script>

<svelte:window on:keydown={onKey} />

{#if m.visible}
    <div class="rw ov" class:still={$reduced} role="group" aria-label={$t('rewind.bar')}>
        <div class="row">
            {#if m.live}
                <span class="badge live" aria-live="polite">{$t('rewind.live')}</span>
            {:else}
                <button class="badge behind" on:click={live} title={$t('rewind.backToLive')} aria-label={$t('rewind.backToLive')}>
                    <span class="dot"></span>{m.behind} · {$t('rewind.backToLive')}
                </button>
            {/if}
            <div class="track" aria-hidden="true">
                <span class="mark" style="left: {Math.round((1 - m.position) * 1000) / 10}%"></span>
            </div>
            <button class="vbtn txt" disabled={!m.back30} on:click={() => go(STEPS[1])} title={$t('rewind.keys')}>{$t('rewind.backThirty')}</button>
            <button class="vbtn txt" disabled={!m.back10} on:click={() => go(STEPS[0])} title={$t('rewind.keys')}>{$t('rewind.backTen')}</button>
            {#if !m.live}
                <button class="vbtn txt" on:click={() => go(-STEPS[0])} title={$t('rewind.keys')}>{$t('rewind.fwdTen')}</button>
            {/if}
            {#if m.clip}
                <button class="vbtn txt" on:click={() => (clipOpen = true)} title={$t('rewind.clipTitle')}>
                    <Icon name="scissors" size={14} />{$t('rewind.clip')}
                </button>
            {/if}
        </div>
        <div class="info small">
            <span>{m.window}</span>
            {#if said}<span>{said}</span>{/if}
            {#if m.noClipsNote}<span class="noclips">{m.noClipsNote}</span>{/if}
            {#if note}<span class="note">{noteText($peerName(note.from) || String(note.from).slice(0, 8), note.seconds, $t)}</span>{/if}
        </div>
    </div>
    {#if clipOpen}<ClipDialog {streamId} windowSeconds={st.windowSeconds} on:close={() => (clipOpen = false)} />{/if}
{/if}

<style>
    .rw {
        position: absolute; left: 8px; right: 8px; bottom: 8px; z-index: 6; display: flex; flex-direction: column; gap: 4px;
        padding: 6px 8px; border-radius: var(--r-md); background: color-mix(in srgb, var(--surface-0, #111) 72%, transparent);
        color: var(--text); backdrop-filter: blur(6px);
        transition: opacity var(--dur-fast) var(--ease-out);
    }
    .rw.still { transition: none; }
    .row { display: flex; align-items: center; gap: 6px; min-width: 0; }
    .badge { flex: none; display: inline-flex; align-items: center; gap: 6px; height: 24px; padding: 0 10px; border-radius: var(--r-pill); font-size: var(--fs-xs); font-weight: var(--fw-semibold); }
    .badge.live { background: var(--live); color: #fff; }
    .badge.behind { border: 1px solid var(--line); background: var(--surface-2); color: var(--text); cursor: pointer; }
    .dot { width: 6px; height: 6px; border-radius: 50%; background: var(--faint); }
    .track { position: relative; flex: 1; min-width: 40px; height: 4px; border-radius: var(--r-pill); background: var(--line); }
    .mark { position: absolute; top: -3px; width: 10px; height: 10px; margin-left: -5px; border-radius: 50%; background: var(--accent); }
    .vbtn.txt { height: 24px; padding: 0 8px; font-size: var(--fs-xs); display: inline-flex; align-items: center; gap: 4px; }
    .info { display: flex; flex-wrap: wrap; gap: 4px 12px; color: var(--muted); }
    .noclips { color: var(--faint); }
    .note { color: var(--accent); }
</style>
