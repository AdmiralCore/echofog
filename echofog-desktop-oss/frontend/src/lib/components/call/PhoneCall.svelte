<script>
    /** The screen of a call of two on the phone: who, for how long, the microphone, the sound, the end. */
    import { onMount } from 'svelte';
    import { peerInfo, callDuration, formatDuration, waitingKey, toggleMute, toggleVideo, endCall } from '../../stores/call.store.js';
    import { callState, callService, videoStreams } from '../../services/call.service.js';
    import { remoteVideo } from '../../phonecamera.js';
    import VideoView from './VideoView.svelte';
    import { callName } from '../../phonecall.js';
    import { peerName } from '../../stores/peers.store.js';
    import Avatar from '../ui/Avatar.svelte';
    import Icon from '../ui/Icon.svelte';
    import { t } from '../../i18n/index.js';

    // how often the route is looked at: a headset may come or go during the call
    const ROUTE_MS = 1500;
    let route = '';
    let speakerWanted = false;

    $: s = $callState;
    // the other person's picture fills the screen; mine is a small window; a refused camera says why
    $: picture = remoteVideo($videoStreams);
    $: own = $videoStreams['local:camera'] || null;
    $: problem = s.cameraProblem;
    $: name = callName($peerInfo.alias, $t('call.phone.unnamed'));
    // a call of a group or of a voice room: who is in it, and "leave" in place of "end"
    $: group = ($peerInfo.chatId || '').startsWith('g:');
    $: who = group ? (s.members || []).map((m) => ({ id: m, name: m === s.self ? $t('call.phone.you') : $peerName(m) })) : [];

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

<div class="phone-call" class:video={!!picture} role="dialog" aria-label={$t('call.call')}>
    {#if picture}<div class="picture"><VideoView stream={picture} fit="cover" /></div>{/if}
    {#if own}<div class="mine" class:rear={s.cameraFacing === 'environment'}><VideoView stream={own} mirror={s.cameraFacing !== 'environment'} fit="cover" /></div>{/if}
    <div class="who">
        <Avatar id={$peerInfo.peerId || name} {name} size={112} />
        <p class="name">{name}</p>
        <p class="state" aria-live="polite">{s.inCall ? formatDuration($callDuration) : $t(waitingKey(s))}</p>
        <p class="route">{route ? $t('call.phone.route.' + route) : ''}</p>
        {#if group}
            <ul class="members" aria-label={$t('call.phone.members', { n: who.length })}>
                {#each who as m (m.id)}<li>{m.name}</li>{/each}
            </ul>
        {/if}
        {#if problem}
            <p class="problem" role="alert">{$t('call.phone.cam' + (problem === 'denied' ? 'Denied' : problem === 'busy' ? 'Busy' : problem === 'none' ? 'None' : problem === 'nosend' ? 'NoSend' : 'Failed'))}</p>
            {#if problem === 'denied'}<button class="settings" on:click={() => callService.openCameraSettings()}>{$t('call.phone.camSettings')}</button>{/if}
        {/if}
    </div>
    <div class="buttons">
        <button class="round" class:on={s.isMicMuted} aria-pressed={s.isMicMuted} disabled={!s.inCall} on:click={toggleMute}>
            <span class="disc"><Icon name={s.isMicMuted ? 'micOff' : 'mic'} size={26} /></span>
            <span>{$t(s.isMicMuted ? 'call.phone.micOff' : 'call.phone.micOn')}</span>
        </button>
        <button class="round" class:on={s.isCameraOn} aria-pressed={s.isCameraOn} disabled={!s.inCall} on:click={toggleVideo}>
            <span class="disc"><Icon name="video" size={26} /></span>
            <span>{$t('call.phone.camera')}</span>
        </button>
        {#if s.isCameraOn}
            <button class="round" on:click={() => callService.flipCamera()}>
                <span class="disc"><Icon name="refresh" size={26} /></span>
                <span>{$t('call.phone.flip')}</span>
            </button>
            <button class="round" class:on={s.cameraHd} aria-pressed={s.cameraHd} on:click={() => callService.setCameraHd(!s.cameraHd)}>
                <span class="disc">HD</span>
                <span>{$t('call.phone.hd')}</span>
            </button>
        {/if}
        <button class="round" class:on={speakerWanted} aria-pressed={speakerWanted} disabled={!route} on:click={speaker}>
            <span class="disc"><Icon name="volume" size={26} /></span>
            <span>{$t('call.phone.speaker')}</span>
        </button>
        <button class="round end" on:click={endCall}>
            <span class="disc"><Icon name="hangup" size={26} /></span>
            <span>{$t(group ? 'call.phone.leave' : 'call.phone.end')}</span>
        </button>
    </div>
</div>

<style>
    .phone-call { position: fixed; inset: 0; z-index: 900; display: flex; flex-direction: column; justify-content: space-between; align-items: center; padding: 12vh 24px 8vh; background: var(--bg, #101216); color: var(--fg, #eef0f4); }
    .who { display: flex; flex-direction: column; align-items: center; gap: 10px; text-align: center; min-width: 0; max-width: 100%; }
    .name { margin: 8px 0 0; font-size: 1.6rem; font-weight: 600; overflow-wrap: anywhere; }
    .state, .route { margin: 0; opacity: 0.75; min-height: 1.4em; }
    .members { list-style: none; margin: 12px 0 0; padding: 0; display: flex; flex-wrap: wrap; justify-content: center; gap: 6px 14px; max-height: 26vh; overflow-y: auto; max-width: 100%; }
    .members li { max-width: 40vw; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; opacity: 0.85; }
    .buttons { display: flex; flex-wrap: wrap; justify-content: center; gap: 18px 22px; position: relative; z-index: 2; }
    .picture { position: absolute; inset: 0; z-index: 0; background: #000; }
    .video .who, .video .buttons { text-shadow: 0 1px 4px rgba(0, 0, 0, 0.7); }
    .video .who { position: relative; z-index: 2; }
    .mine { position: absolute; top: 12px; right: 12px; z-index: 3; width: 28vw; max-width: 140px; aspect-ratio: 3 / 4; border-radius: 12px; overflow: hidden; background: #000; border: 1px solid rgba(255, 255, 255, 0.35); }
    .problem { margin: 6px 0 0; max-width: 28em; }
    .settings { background: var(--surface-2, #262a33); color: inherit; border: 0; border-radius: 999px; padding: 8px 16px; }
    .round { display: flex; flex-direction: column; align-items: center; gap: 8px; background: none; border: 0; padding: 0; color: inherit; font-size: 0.85rem; }
    .disc { display: grid; place-items: center; width: 68px; height: 68px; border-radius: 50%; background: var(--surface-2, #262a33); }
    .on .disc { background: var(--fg, #eef0f4); color: var(--bg, #101216); }
    .end .disc { background: var(--danger, #d9443f); color: #fff; }
    .round:disabled { opacity: 0.45; }
</style>
