<script>
    /**
     * Cutting a clip of a watched stream: the length, the cut (the core refuses here too when clips are off), a
     * preview of the file, the size, and the choice to send it to the chat of the call or to throw it away. The clip
     * has the picture and sound of the stream, not the voices of the call; the dialog says so.
     */
    import { createEventDispatcher, onDestroy } from 'svelte';
    import { t } from '../../i18n/index.js';
    import { reduced } from '../../motion.js';
    import { cutClip, previewUrl, sendClip, discardClip, chatTarget } from '../../stores/rewind.js';
    import { clipLengths, clipRefusal, sizeNote, MAX_CLIP } from '../../rewind.js';
    import { callState } from '../../services/call.service.js';
    import Modal from '../ui/Modal.svelte';

    export let streamId = '';
    export let windowSeconds = 0;
    const dispatch = createEventDispatcher();

    $: lengths = clipLengths(windowSeconds);
    let len = 0;
    $: if (!len || !lengths.includes(len)) len = lengths[lengths.length - 1] || 0;

    let busy = '';
    let error = '';
    let clip = null;
    let url = '';
    let sent = false;
    $: target = chatTarget();

    async function cut() {
        error = '';
        busy = 'cut';
        const r = await cutClip(streamId, Math.min(len, MAX_CLIP));
        if (r.error) {
            busy = '';
            error = clipRefusal(r.error, $t);
            return;
        }
        clip = r.clip;
        try {
            url = await previewUrl(clip.path, clip.bytes);
        } catch (_) {
            url = ''; // the preview could not be read: the clip can still be sent or thrown away
        }
        busy = '';
    }

    async function send() {
        if (!clip || !target) return;
        error = '';
        busy = 'send';
        try {
            await sendClip(target, clip, { callId: $callState.callId, streamId, seconds: clip.seconds });
            sent = true;
            clip = null;
        } catch (err) {
            error = clipRefusal((err && (err.message || String(err))) || '', $t);
            if (error === $t('rewind.err.other')) error = $t('rewind.err.send');
        }
        busy = '';
    }

    async function discard() {
        const c = clip;
        clip = null;
        if (c) await discardClip(c.path);
        close();
    }

    function close() {
        dispatch('close');
    }

    onDestroy(() => {
        if (url) URL.revokeObjectURL(url);
        if (clip) discardClip(clip.path); // a clip that was neither sent nor thrown away goes with the dialog
    });
</script>

<Modal width={520} label={$t('rewind.clipTitle')} on:close={close}>
    <section class="clip" class:still={$reduced}>
        <h2>{$t('rewind.clipTitle')}</h2>
        {#if sent}
            <p role="status">{$t('rewind.sent')}</p>
            <button class="primary" on:click={close}>{$t('rewind.close')}</button>
        {:else if !clip}
            <fieldset class="lens" disabled={!!busy}>
                <legend class="small muted">{$t('rewind.len')}</legend>
                {#each lengths as n (n)}
                    <label class="len"><input type="radio" bind:group={len} value={n} />{$t('rewind.len.n', { n })}</label>
                {/each}
            </fieldset>
            <p class="small muted">{$t('rewind.voices')}</p>
            <div class="acts">
                <button class="primary" disabled={!len || !!busy} on:click={cut}>{busy === 'cut' ? $t('rewind.cutting') : $t('rewind.cut')}</button>
                <button class="ghost" on:click={close}>{$t('rewind.close')}</button>
            </div>
        {:else}
            <h3 class="small muted">{$t('rewind.preview')}</h3>
            {#if url}<video class="pv" src={url} controls playsinline preload="metadata"><track kind="captions" /></video>{/if}
            <p class="small">{sizeNote(clip.bytes, $t)} · {$t('rewind.len.n', { n: Math.round(clip.seconds) })}</p>
            <p class="small muted">{$t('rewind.voices')}</p>
            {#if !target}<p class="small err" role="alert">{$t('rewind.noChat')}</p>{/if}
            <div class="acts">
                <button class="primary" disabled={!target || busy === 'send'} on:click={send}>{busy === 'send' ? $t('rewind.sending') : $t('rewind.send')}</button>
                <button class="ghost" disabled={busy === 'send'} on:click={discard}>{$t('rewind.discard')}</button>
            </div>
        {/if}
        {#if error}<p class="small err" role="alert">{error}</p>{/if}
    </section>
</Modal>

<style>
    .clip { display: flex; flex-direction: column; gap: var(--sp-3, 12px); padding: var(--sp-4, 16px); }
    h2 { margin: 0; font-size: var(--fs-lg); }
    h3 { margin: 0; }
    .lens { display: flex; gap: 14px; border: 0; padding: 0; margin: 0; }
    .len { display: inline-flex; align-items: center; gap: 6px; }
    .pv { width: 100%; max-height: 40vh; border-radius: var(--r-md); background: #000; }
    .acts { display: flex; gap: 8px; }
    .err { color: var(--danger, #e5484d); }
</style>
