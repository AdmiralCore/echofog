<script context="module">
    import { toneCss } from '../toneregistry.js';

    // the style sheet of all the tones, made from the registry, goes into the page once
    let installed = false;
    function install() {
        if (installed || typeof document === 'undefined' || !document.head) return;
        const sheet = document.createElement('style');
        sheet.setAttribute('data-tones', '');
        sheet.textContent = toneCss();
        document.head.appendChild(sheet);
        installed = true;
    }

    // four tongues of flame behind the letters of a short shout, each with its own phase
    const FLAMES = [4, 29, 54, 79]
        .map((x, k) => `<svg class="flame" viewBox="0 0 10 20" style="left:${x}%;--i:${k}" aria-hidden="true"><path d="M5 0C8 6 10 11 10 14a5 5 0 0 1-10 0C0 11 2 6 5 0z" fill="#ff7a00"/><path d="M5 8c2 3 3 5 3 7a3 3 0 0 1-6 0c0-2 1-4 3-7z" fill="#ffe34d"/></svg>`)
        .join('');
    const FLAMES_MAX = 40; // a longer shout burns by its letters alone
</script>

<script>
    // The one text with a tone (docs/protocol/v2/tones.md): the chat bubble, the comments over the stream and the
    // tone lists all draw it. The looks and movements are in lib/toneregistry.js.
    import { onMount } from 'svelte';
    import { toneEntry, toneStyleString, toneUnits } from '../toneregistry.js';
    import { toneClass } from '../tones.js';
    import { watchToneVisible } from '../tonevisible.js';

    export let tone = '';
    export let text = ''; // the plain text, or
    export let parts = null; // its pieces: { text, href?, title?, mark?, cls? }
    export let video = false; // drawn over a picture: the tone's own colours
    export let still = false; // motion is off: the static look only
    export let watch = true; // move only while on the screen (false where the text is known to be seen)
    export let glyph = true;
    export let openLink = null; // (event, href) for a press on a link

    install();

    let node;
    let seen = !watch;
    onMount(() => (watch ? watchToneVisible(node, (v) => { seen = v; }) : undefined));

    $: entry = toneEntry(tone);
    $: list = parts || [{ text }];
    $: units = entry ? toneUnits(list) : list.map((p) => ({ ...p, chunks: [{ space: p.text }] }));
    $: length = list.reduce((n, p) => n + p.text.length, 0);
    $: base = toneClass(tone, still);
    $: classes = !still && !seen ? base.replace(' anim', ' idle') : base;
    $: look = toneStyleString(tone, video ? 'video' : 'chat');
</script>

<span bind:this={node} class="tone-text {classes} {video ? 'video' : 'chat'}" data-tone={entry ? tone : null} style={look || null}>{#if entry?.deco === 'flames' && !still && length <= FLAMES_MAX}{@html FLAMES}{/if}{#if glyph && entry}<span class="tg g" style="--i:-1">{@html entry.glyph}</span>{/if}{#each units as p}<svelte:element this={p.href ? 'a' : 'span'} href={p.href || null} title={p.title || null} rel={p.href ? 'noreferrer noopener' : null} on:click={(e) => p.href && openLink?.(e, p.href)}><svelte:element this={p.mark ? 'mark' : 'span'} class={p.cls || null}>{#each p.chunks as c}{#if c.word}<span class="w" style="--i:{c.word[0].i}">{#each c.word as g}<span class="g" class:em={g.emoji} data-ch={g.ch} style="--i:{g.i}">{g.ch}</span>{/each}</span>{:else}{c.space}{/if}{/each}</svelte:element></svelte:element>{/each}{#if entry?.deco === 'hearts'}<span class="tone-hearts" aria-hidden="true">♥</span>{/if}</span>
