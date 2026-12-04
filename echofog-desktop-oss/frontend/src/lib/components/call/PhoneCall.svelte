<script>
    /** The screen of a call of two on the phone: who, for how long, the microphone, the sound, the end. */
    import { onMount } from 'svelte';
    import { peerInfo, callDuration, formatDuration, waitingKey, toggleMute, endCall } from '../../stores/call.store.js';
    import { callState } from '../../services/call.service.js';
    import { callName } from '../../phonecall.js';
    import Avatar from '../ui/Avatar.svelte';
    import Icon from '../ui/Icon.svelte';
    import { t } from '../../i18n/index.js';

    // how often the route is looked at: a headset may come or go during the call
    const ROUTE_MS = 1500;
    let route = '';
    let speakerWanted = false;

    $: s = $callState;
    $: name = callName($peerInfo.alias, $t('call.phone.unnamed'));

    const take = (r) => { route = r?.route || ''; };
    async function look() {
        try { take(await window.__efandroid.call.route()); } catch (_) { /* the host is gone */ }
    }
    async function speaker() {
        speakerWanted = !speakerWanted;
        try { take(await window.__efandroid.call.speaker(speakerWanted)); } catch (_) { /* the host is gone */ }
    }
    onMount(() => {
        look();
        const timer = setInterval(look, ROUTE_MS);
        return () => clearInterval(timer);
    });
</script>

<div class="phone-call" role="dialog" aria-label={$t('call.call')}>
    <div class="who">
        <Avatar id={$peerInfo.peerId || name} {name} size={112} />
        <p class="name">{name}</p>
        <p class="state" aria-live="polite">{s.inCall ? formatDuration($callDuration) : $t(waitingKey(s))}</p>
        <p class="route">{route ? $t('call.phone.route.' + route) : ''}</p>
    </div>
    <div class="buttons">
        <button class="round" class:on={s.isMicMuted} aria-pressed={s.isMicMuted} disabled={!s.inCall} on:click={toggleMute}>
            <span class="disc"><Icon name={s.isMicMuted ? 'micOff' : 'mic'} size={26} /></span>
            <span>{$t(s.isMicMuted ? 'call.phone.micOff' : 'call.phone.micOn')}</span>
        </button>
        <button class="round" class:on={speakerWanted} aria-pressed={speakerWanted} disabled={!route} on:click={speaker}>
            <span class="disc"><Icon name="volume" size={26} /></span>
            <span>{$t('call.phone.speaker')}</span>
        </button>
        <button class="round end" on:click={endCall}>
            <span class="disc"><Icon name="hangup" size={26} /></span>
            <span>{$t('call.phone.end')}</span>
        </button>
    </div>
</div>

<style>
    .phone-call { position: fixed; inset: 0; z-index: 900; display: flex; flex-direction: column; justify-content: space-between; align-items: center; padding: 12vh 24px 8vh; background: var(--bg, #101216); color: var(--fg, #eef0f4); }
    .who { display: flex; flex-direction: column; align-items: center; gap: 10px; text-align: center; min-width: 0; max-width: 100%; }
    .name { margin: 8px 0 0; font-size: 1.6rem; font-weight: 600; overflow-wrap: anywhere; }
    .state, .route { margin: 0; opacity: 0.75; min-height: 1.4em; }
    .buttons { display: flex; gap: 28px; }
    .round { display: flex; flex-direction: column; align-items: center; gap: 8px; background: none; border: 0; padding: 0; color: inherit; font-size: 0.85rem; }
    .disc { display: grid; place-items: center; width: 68px; height: 68px; border-radius: 50%; background: var(--surface-2, #262a33); }
    .on .disc { background: var(--fg, #eef0f4); color: var(--bg, #101216); }
    .end .disc { background: var(--danger, #d9443f); color: #fff; }
    .round:disabled { opacity: 0.45; }
</style>
