<script>
    /**
     * The call stage's note that the call goes through a relay: "via relay · 48 ms", or in a group
     * "2 of 5 via relay". Calm unless the relay costs the call something people notice (a slow
     * round trip, a stream held back). It opens the panel that says why and what helps.
     */
    import { onMount, onDestroy } from 'svelte';
    import { App } from '../../api.js';
    import { callState } from '../../services/call.service.js';
    import { badgeOf } from '../../callpath.js';
    import Icon from '../ui/Icon.svelte';
    import Popover from '../ui/Popover.svelte';
    import CallPathPanel from './CallPathPanel.svelte';
    import { protocolRunning } from './protocol.js';
    import { t } from '../../i18n/index.js';

    // each look also pings the relayed links once, which the next look reports
    const EVERY_MS = 3000;

    let path = null;
    let open = false;
    let anchor;
    let timer;
    let ready = false;
    // 1 or 2 once the core has answered; null while unknown, so no v1-only call is made
    let proto = null;
    $: v1 = proto === 1;

    async function checkProtocol() {
        proto = (await protocolRunning()) || null;
    }

    async function load() {
        if (!v1 || !ready) {
            path = null;
            return;
        }
        if (!inCall) {
            path = null;
            return;
        }
        try {
            path = await App.GetCallPath();
        } catch (_) {
            path = null; // an older core: no badge (the failed call is in the log already)
        }
    }

    // the call state changes with every voice level; only joining and leaving matter here
    $: inCall = $callState.inCall;
    $: inCall, ready, load();
    $: badge = badgeOf(path);
    $: if (!badge) open = false;

    onMount(async () => {
        await checkProtocol();
        ready = true;
        timer = setInterval(() => {
            if (!proto) checkProtocol(); // a refusal is retried, never remembered
            load();
        }, EVERY_MS);
    });
    onDestroy(() => clearInterval(timer));
</script>

{#if badge && v1}
    <button
        bind:this={anchor}
        class="path-badge shrink-0"
        class:warn={badge.warn}
        class:direct={badge.direct}
        class:open
        title={$t(badge.direct ? 'callpath.badgeDirectTitle' : 'callpath.badgeTitle')}
        aria-haspopup="dialog"
        aria-expanded={open}
        on:click={() => (open = !open)}
    >
        <Icon name={badge.direct ? 'check' : 'relay'} size={12} />
        <span>{$t(badge.key, badge.params)}</span>
    </button>
{/if}

{#if open && badge}
    <Popover {anchor} width={380} label={$t('callpath.title')} on:close={() => (open = false)}>
        <CallPathPanel {path} on:changed={load} />
    </Popover>
{/if}

<style>
    .path-badge {
        display: inline-flex; align-items: center; gap: 4px; height: 20px; padding: 0 7px; border: none;
        border-radius: var(--r-sm); background: var(--badge-bg); color: var(--badge-text); font-size: var(--fs-2xs);
        font-weight: var(--fw-semibold); font-variant-numeric: tabular-nums; white-space: nowrap;
    }
    .path-badge.direct { background: var(--ok-soft); color: var(--ok-fg); }
    .path-badge:hover:not(:disabled), .path-badge.open { background: var(--ok-soft); border: none; filter: brightness(1.15); }
    .path-badge.warn { background: var(--warn-soft); color: var(--warn-fg); }
    .path-badge:focus-visible { outline: 2px solid var(--accent-ring); outline-offset: 1px; }
</style>
