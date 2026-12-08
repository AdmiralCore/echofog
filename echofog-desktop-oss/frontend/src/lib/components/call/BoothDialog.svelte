<script>
    /**
     * The photo booth of a call (MSG-BOOTH-1): a snapshot of the tiles this screen shows, with a frame. The room is told
     * when the dialog opens (the core refuses here too when the room has the booth off); the picture is previewed, may
     * be saved as a PNG or sent to the chat of the call as an ordinary file, or thrown away. The dialog says that a ban on
     * snapshots does not guard against recording the screen.
     */
    import { createEventDispatcher, onDestroy } from 'svelte';
    import { t } from '../../i18n/index.js';
    import { takeBooth, sendBooth, exportBooth, discardBooth, boothTarget } from '../../stores/booth.js';
    import Modal from '../ui/Modal.svelte';

    export let group = '';
    export let room = '';
    export let callId = '';
    /** the element of the stage whose tiles are photographed */
    export let root = null;
    /** the frame's fields (the whitelist is applied again before drawing) */
    export let frame = {};
    const dispatch = createEventDispatcher();

    let busy = 'take';
    let error = '';
    let shot = null; // { path, dataUrl, tiles }
    let sent = false;
    let saved = '';
    $: target = boothTarget();

    // the room is asked once, when the dialog is made
    (async () => {
        const r = await takeBooth({ group, room, callId, root, frame });
        busy = '';
        if (r.error) error = r.error;
        else shot = r;
    })();

    async function send() {
        if (!shot || !target) return;
        error = '';
        busy = 'send';
        try {
            await sendBooth(target, shot.path);
            sent = true;
            shot = null;
        } catch (_) {
            error = $t('booth.err.send');
        }
        busy = '';
    }

    async function save() {
        if (!shot) return;
        error = '';
        busy = 'save';
        try {
            saved = await exportBooth(shot.path);
        } catch (_) {
            error = $t('booth.err.save');
        }
        busy = '';
    }

    async function discard() {
        const s = shot;
        shot = null;
        if (s) await discardBooth(s.path);
        close();
    }

    function close() {
        dispatch('close');
    }

    onDestroy(() => {
        if (shot) discardBooth(shot.path); // a picture that was neither sent nor thrown away goes with the dialog
    });
</script>

<Modal width={640} label={$t('booth.title')} on:close={close}>
    <section class="booth">
        <h2>{$t('booth.title')}</h2>
        {#if busy === 'take'}
            <p class="small muted" role="status">{$t('booth.taking')}</p>
        {:else if sent}
            <p role="status">{$t('booth.sent')}</p>
            <button class="primary" data-act="close" on:click={close}>{$t('booth.close')}</button>
        {:else if shot}
            <h3 class="small muted">{$t('booth.preview')}</h3>
            <img class="pv" src={shot.dataUrl} alt={$t('booth.preview')} />
            <p class="small">{$t('booth.tiles', { n: shot.tiles })}</p>
            <p class="small muted">{$t('booth.honest')}</p>
            {#if !target}<p class="small err">{$t('booth.noChat')}</p>{/if}
            {#if saved}<p class="small" role="status">{$t('booth.saved', { n: saved })}</p>{/if}
            <div class="acts">
                <button class="primary" data-act="send" disabled={!target || busy === 'send'} on:click={send}>{busy === 'send' ? $t('booth.sending') : $t('booth.send')}</button>
                <button class="ghost" data-act="save" disabled={busy === 'save'} on:click={save}>{busy === 'save' ? $t('booth.saving') : $t('booth.save')}</button>
                <button class="ghost" data-act="discard" disabled={busy === 'send'} on:click={discard}>{$t('booth.discard')}</button>
            </div>
        {:else}
            <button class="ghost" data-act="close" on:click={close}>{$t('booth.close')}</button>
        {/if}
        {#if error}<p class="small err" role="alert">{error}</p>{/if}
    </section>
</Modal>

<style>
    .booth { display: flex; flex-direction: column; gap: var(--sp-3, 12px); padding: var(--sp-4, 16px); }
    h2 { margin: 0; font-size: var(--fs-lg); }
    h3 { margin: 0; }
    .pv { width: 100%; max-height: 50vh; object-fit: contain; border-radius: var(--r-md); background: #000; }
    .acts { display: flex; gap: 8px; flex-wrap: wrap; }
    .err { color: var(--danger, #e5484d); }
</style>
