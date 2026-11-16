<script>
    /**
     * A button that copies `text`. The icon "copy" turns into a tick for a moment (lib/copyflag.js) and back; with
     * `label` the words change too ("Copy" / "Copied"). Without motion the icon still changes: only the fade goes.
     */
    import { onDestroy } from 'svelte';
    import Icon from './Icon.svelte';
    import { copy } from '../../api.js';
    import { t } from '../../i18n/index.js';
    import { createCopyFlag } from '../../copyflag.js';

    export let text = '';
    export let title = '';
    export let size = 16;
    export let label = false;
    export let className = '';

    const flag = createCopyFlag();
    onDestroy(() => flag.reset());

    async function press() {
        let ok = false;
        try { ok = !!(await copy(text)); } catch (_) { ok = false; }
        flag.done(ok);
    }
</script>

<button type="button" class="copy {className}" class:done={$flag} class:labeled={label} title={title || $t('common.copy')}
    aria-label={$flag ? $t('common.copied') : (title || $t('common.copy'))} on:click={press}>
    <span class="ic" aria-hidden="true">
        <span class="a"><Icon name="copy" {size} /></span>
        <span class="b"><Icon name="check" {size} /></span>
    </span>
    {#if label}<span class="lbl">{$flag ? $t('common.copied') : $t('common.copy')}</span>{/if}
    <span class="sr" role="status" aria-live="polite">{$flag ? $t('common.copied') : ''}</span>
</button>

<style>
    .copy { display: inline-flex; align-items: center; gap: 6px; }
    .ic { position: relative; display: inline-grid; place-items: center; }
    .ic > span { grid-area: 1 / 1; display: inline-flex; transition: opacity var(--dur-fast) var(--ease-out), transform var(--dur-fast) var(--spring); }
    .b { opacity: 0; transform: scale(0.6); }
    .done .a { opacity: 0; transform: scale(0.6); }
    .done .b { opacity: 1; transform: none; color: var(--accent); }
    .sr { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); }
</style>
