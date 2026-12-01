<script>
    // The one overlay layer over the picture of a stream (MSG-FUN-4, MSG-DANMAKU-1): the scrawls that anybody in the
    // call draws and the running comments. Both are call events (docs/protocol/v2/call-events.md): this layer
    // subscribes to the bus of call events and draws what the node accepted, within the video FRAME (the
    // picture without the black bars), never the window. What it draws at once is bounded; under reduced
    // motion (the system's, or the user's own .still) scrawls are drawn whole and comments stand still.
    import { onMount, onDestroy } from 'svelte';
    import { callBus, boundedPush } from '../../callevents.js';
    import {
        frameRect, pointToFrame, colorCss, segmentAlpha, visiblePoints, createLanes, toneStyle, validComment,
        stillComments, overlayStill, SCRAWL_MAX, DANMAKU_MAX, HUD_TOP,
        smoothPath, taperWidth, toneEffect, splitGraphemes,
    } from '../../overlay.js';
    import { toneGlyph } from '../../toneglyphs.js';
    import { TONES } from '../../tones.js';
    import { motionReduced, reducedMotionPreferred, reduceMotionPref } from '../../stores/feed.js';
    import { overlayPrefs } from '../../stores/overlay.js';
    import { roomSwitches, sendScrawl, sendComment } from '../../stores/call.store.js';
    import { callService } from '../../services/call.service.js';
    import { t } from '../../i18n/index.js';
    import IconButton from '../ui/IconButton.svelte';
    import Icon from '../ui/Icon.svelte';

    /** the size of the stream's picture; 0 until it is known (then 16:9 is taken, or the video element's own) */
    export let streamW = 0;
    export let streamH = 0;

    let host;
    let canvas;
    let boxW = 0;
    let boxH = 0;
    let vidW = 0;
    let vidH = 0;
    let layer; // the tracks of running comments
    let drawing = false;
    let commenting = false;
    let text = '';
    let tone = '';

    $: still = overlayStill(reducedMotionPreferred(), $reduceMotionPref);
    $: rect = frameRect(boxW, boxH, streamW || vidW, streamH || vidH);
    $: scrawlsOn = $overlayPrefs.scrawls && $roomSwitches.scrawl !== false;
    $: commentsOn = $overlayPrefs.comments && $roomSwitches.danmaku !== false;
    $: roomScrawls = $roomSwitches.scrawl !== false;
    $: roomComments = $roomSwitches.danmaku !== false;

    // the picture's own size, when the stream's info did not say: the video element beside this layer
    function readVideo() {
        const v = host?.parentElement?.querySelector('video');
        if (v && v.videoWidth) { vidW = v.videoWidth; vidH = v.videoHeight; }
    }

    // ---- scrawls: segments on one canvas, redrawn only while something is alive -------------------------
    let segs = [];
    let seq = 0;
    let raf = 0;

    function onScrawl(e) {
        if (!scrawlsOn) return;
        segs = boundedPush(segs, { id: ++seq, at: performance.now(), color: e.color, width: e.width, points: e.points }, SCRAWL_MAX);
        if (!raf) raf = requestAnimationFrame(paint);
    }

    function paint(now) {
        raf = 0;
        if (!canvas) return;
        const dpr = window.devicePixelRatio || 1;
        const w = Math.max(1, Math.round(rect.w * dpr));
        const h = Math.max(1, Math.round(rect.h * dpr));
        if (canvas.width !== w || canvas.height !== h) { canvas.width = w; canvas.height = h; }
        const ctx = canvas.getContext('2d');
        ctx.clearRect(0, 0, w, h);
        segs = segs.filter((s) => now - s.at < 3000);
        const unit = Math.max(2, rect.w / 400) * dpr;
        for (const s of segs) {
            const age = now - s.at;
            const pts = visiblePoints(s, age, still);
            if (!pts.length) continue;
            ctx.globalAlpha = segmentAlpha(age, still);
            ctx.strokeStyle = colorCss(s.color);
            ctx.lineCap = 'round';
            ctx.lineJoin = 'round';
            // the neon glow: the shadow is set on this stroke only, never on the whole canvas (STREAM-FX-1)
            ctx.shadowColor = colorCss(s.color);
            ctx.shadowBlur = still ? 0 : 6 * dpr;
            const pen = s.width * unit;
            const sm = smoothPath(pts.map((p) => ({ x: (p.x / 4095) * w, y: (p.y / 4095) * h })));
            if (sm.length === 1) sm.push({ x: sm[0].x + 0.1, y: sm[0].y });
            const last = sm.length - 1;
            if (sm.length <= 60) {
                // a curve per piece, each at its own width: the ends taper
                for (let i = 1; i <= last; i++) {
                    ctx.lineWidth = pen * taperWidth(i - 1, last, 1);
                    ctx.beginPath();
                    ctx.moveTo(sm[i - 1].x, sm[i - 1].y);
                    if (sm[i].ctrl) ctx.quadraticCurveTo(sm[i].ctrl.x, sm[i].ctrl.y, sm[i].x, sm[i].y);
                    else ctx.lineTo(sm[i].x, sm[i].y);
                    ctx.stroke();
                }
            } else {
                // a long stroke: one curve at the full pen (no per-piece cost)
                ctx.lineWidth = pen;
                ctx.beginPath();
                ctx.moveTo(sm[0].x, sm[0].y);
                for (let i = 1; i <= last; i++) {
                    if (sm[i].ctrl) ctx.quadraticCurveTo(sm[i].ctrl.x, sm[i].ctrl.y, sm[i].x, sm[i].y);
                    else ctx.lineTo(sm[i].x, sm[i].y);
                }
                ctx.stroke();
            }
            ctx.shadowBlur = 0;
        }
        if (segs.length) raf = requestAnimationFrame(paint);
        else ctx.clearRect(0, 0, w, h);
    }

    // ---- running comments: tracks of the frame, one animation each, never two on top of each other ----
    let lanes = createLanes(1, 1);
    $: lanes = createLanes(rect.w || 1, rect.h || 1, 28, { top: HUD_TOP }); // below the player's HUD
    let active = 0;
    let stillList = [];
    let stillShown = [];
    let stillTimer;
    let cseq = 0;

    function onDanmaku(e) {
        if (!commentsOn) return;
        if (still) {
            stillList = boundedPush(stillList, { id: ++cseq, text: e.text, tone: e.tone, at: Date.now() }, DANMAKU_MAX);
            refreshStill();
            return;
        }
        if (!layer || active >= DANMAKU_MAX || !rect.w) return;
        const el = document.createElement('span');
        // the tone's glyph (our own constant SVG), then the text as graphemes, each one animated on its own
        el.className = 'dm' + (still ? '' : ' ' + toneEffect(e.tone));
        const glyph = toneGlyph(e.tone);
        if (glyph) el.insertAdjacentHTML('beforeend', `<span class="gl">${glyph}</span>`);
        splitGraphemes(e.text).forEach((g, i) => {
            const s = document.createElement('span');
            s.className = 'g';
            s.style.setProperty('--i', String(i));
            s.textContent = g;
            el.appendChild(s);
        });
        Object.assign(el.style, toneStyle(e.tone), { visibility: 'hidden' });
        layer.appendChild(el);
        const width = el.offsetWidth;
        const placed = lanes.place({ width, length: Array.from(e.text).length, now: performance.now() });
        if (!placed) { el.remove(); return; } // no free track: dropped on this screen, not queued
        active++;
        el.style.top = placed.y + 'px';
        el.style.visibility = 'visible';
        const run = el.animate([{ transform: `translateX(${rect.w}px)` }, { transform: `translateX(${-width}px)` }], { duration: placed.duration * 1000, easing: 'linear', fill: 'forwards' });
        run.onfinish = () => { el.remove(); active--; };
    }

    function refreshStill() {
        stillShown = stillComments(stillList, Date.now());
        clearTimeout(stillTimer);
        if (stillShown.length) stillTimer = setTimeout(refreshStill, 500);
    }

    // ---- drawing: pointer to frame, a segment about every 220 ms --------------------------------------
    let pts = [];
    let segStart = 0;
    let lastFlush = 0;
    let pressed = false;
    let flushTimer;

    function add(e) {
        const r = host.getBoundingClientRect();
        const p = pointToFrame(e.clientX - r.left, e.clientY - r.top, rect); // a pointer on a black bar draws nothing
        if (!p) return;
        if (!pts.length) segStart = performance.now();
        pts.push({ t: Math.round(performance.now() - segStart), x: p.x, y: p.y });
        if (pts.length >= 20) flush(false);
    }

    function flush(end) {
        const now = performance.now();
        if (!pts.length || (!end && now - lastFlush < 220)) return;
        const send = pts.slice(0, 24);
        const last = send[send.length - 1];
        lastFlush = now;
        sendScrawl(2, send).then((note) => { if (note && !/Слишком часто/.test(note)) callService.notify(note); });
        pts = end ? [] : [{ t: 0, x: last.x, y: last.y }];
        segStart = now;
    }

    function down(e) {
        if (e.button !== 0) return;
        pressed = true;
        pts = [];
        e.currentTarget.setPointerCapture?.(e.pointerId);
        add(e);
        flushTimer = setInterval(() => flush(false), 220);
    }
    const move = (e) => { if (pressed) add(e); };
    function up() {
        if (!pressed) return;
        pressed = false;
        clearInterval(flushTimer);
        flush(true);
    }

    // ---- the comment line -------------------------------------------------------------------------------
    async function submit() {
        const clean = validComment(text);
        if (!clean) { callService.notify($t('call.ov.tooLong')); return; }
        const note = await sendComment(clean, tone);
        if (note) callService.notify(note);
        else text = '';
    }

    const offs = [];
    onMount(() => {
        offs.push(callBus.on('scrawl', onScrawl), callBus.on('danmaku', onDanmaku));
        readVideo();
        const v = host?.parentElement?.querySelector('video');
        v?.addEventListener('loadedmetadata', readVideo);
        offs.push(() => v?.removeEventListener('loadedmetadata', readVideo));
    });
    onDestroy(() => {
        offs.forEach((f) => f());
        if (raf) cancelAnimationFrame(raf);
        clearInterval(flushTimer);
        clearTimeout(stillTimer);
    });
</script>

<div bind:this={host} class="ov-root" bind:clientWidth={boxW} bind:clientHeight={boxH}>
    <div class="frame" style="left:{rect.x}px;top:{rect.y}px;width:{rect.w}px;height:{rect.h}px" aria-hidden="true">
        <canvas bind:this={canvas} class="scrawls"></canvas>
        <div bind:this={layer} class="tracks"></div>
        {#if still && commentsOn && stillShown.length}
            <div class="still-lines">
                {#each stillShown as c (c.id)}
                    <span class="dm still" style={Object.entries(toneStyle(c.tone)).map(([k, v]) => `${k.replace(/[A-Z]/g, (m) => '-' + m.toLowerCase())}:${v}`).join(';')}><span class="gl">{@html toneGlyph(c.tone)}</span>{c.text}</span>
                {/each}
            </div>
        {/if}
    </div>

    {#if drawing && scrawlsOn}
        <!-- svelte-ignore a11y-no-static-element-interactions -->
        <div class="capture" on:pointerdown={down} on:pointermove={move} on:pointerup={up} on:pointercancel={up}></div>
    {/if}

    <div class="tools ov">
        {#if commenting}
            <form class="cform" on:submit|preventDefault={submit}>
                <input class="cin" bind:value={text} maxlength="120" placeholder={$t('call.ov.commentPlaceholder')} aria-label={$t('call.ov.comment')} />
                <select class="ctone" bind:value={tone} aria-label={$t('call.ov.tone')}>
                    <option value="">—</option>
                    {#each TONES as code}<option value={code}>{$t('chats.tone.' + code)}</option>{/each}
                </select>
                <button class="csend" type="submit" aria-label={$t('call.ov.send')}><Icon name="send" size={16} /></button>
            </form>
        {/if}
        <IconButton size="sm" icon="edit" label={drawing ? $t('call.ov.drawOff') : $t('call.ov.draw')} pressed={drawing} disabled={!scrawlsOn}
            on:click={() => { drawing = !drawing; }} />
        <IconButton size="sm" icon="message" label={$t('call.ov.comment')} pressed={commenting} disabled={!roomComments}
            on:click={() => { commenting = !commenting; }} />
        <IconButton size="sm" icon={$overlayPrefs.scrawls ? 'eye' : 'eyeOff'} label={$overlayPrefs.scrawls ? $t('call.ov.hideScrawls') : $t('call.ov.showScrawls')}
            on:click={() => overlayPrefs.update((p) => ({ ...p, scrawls: !p.scrawls }))} />
        <IconButton size="sm" icon={$overlayPrefs.comments ? 'bell' : 'bellOff'} label={$overlayPrefs.comments ? $t('call.ov.hideComments') : $t('call.ov.showComments')}
            on:click={() => overlayPrefs.update((p) => ({ ...p, comments: !p.comments }))} />
    </div>
</div>

<style>
    .ov-root { position: absolute; inset: 0; pointer-events: none; z-index: 30; }
    .frame { position: absolute; overflow: hidden; pointer-events: none; }
    .scrawls { position: absolute; inset: 0; width: 100%; height: 100%; }
    .tracks { position: absolute; inset: 0; }
    :global(.ov-root .dm) {
        position: absolute; left: 0; white-space: nowrap; font-size: 20px; line-height: 28px; font-weight: 600; color: #fff;
        text-shadow: 0 1px 3px rgba(0, 0, 0, 0.85); will-change: transform;
    }
    .still-lines { position: absolute; left: 0; right: 0; bottom: 8%; display: flex; flex-direction: column; align-items: center; gap: 2px; }
    .still-lines :global(.dm.still) { position: static; white-space: normal; text-align: center; padding: 0 12px; }
    /* STREAM-FX-1: the tone's look. Only transform and opacity animate (the compositor); the glyph is our own SVG. */
    :global(.ov-root .gl) { display: inline-block; width: 1em; height: 1em; vertical-align: -0.15em; margin-right: 0.25em; }
    :global(.ov-root .gl svg) { width: 100%; height: 100%; }
    :global(.ov-root .g) { display: inline-block; }
    :global(.ov-root .fx-joy .g) { animation: fx-wave 1.1s ease-in-out infinite; animation-delay: calc(var(--i) * 90ms); }
    :global(.ov-root .fx-shout .g) { animation: fx-flick 0.5s steps(2) infinite; }
    :global(.ov-root .fx-cry .g) { animation: fx-drip 1.6s ease-in infinite; animation-delay: calc(var(--i) * 60ms); }
    :global(.ov-root .fx-sad .g) { animation: fx-sink 2.4s ease-in-out infinite alternate; }
    :global(.ov-root .fx-scared .g) { animation: fx-shake 0.18s linear infinite; }
    :global(.ov-root .fx-whisper .g) { animation: fx-glow 2.2s ease-in-out infinite; }
    :global(.ov-root .fx-sarcasm .g) { animation: fx-skew 2s ease-in-out infinite; }
    :global(.ov-root .fx-love .g) { animation: fx-pulse 1s ease-in-out infinite; animation-delay: calc(var(--i) * 70ms); }
    :global(.ov-root .fx-mystic .g) { animation: fx-glow 1.6s ease-in-out infinite; animation-delay: calc(var(--i) * 40ms); }
    /* global names: the rules above reference them from :global selectors, so Svelte must not rename them */
    @keyframes -global-fx-wave { 0%, 100% { transform: translateY(0); } 50% { transform: translateY(-4px); } }
    @keyframes -global-fx-flick { 0% { opacity: 1; } 50% { opacity: 0.72; } 100% { opacity: 1; } }
    @keyframes -global-fx-drip { 0% { transform: translateY(0); opacity: 1; } 100% { transform: translateY(6px); opacity: 0.45; } }
    @keyframes -global-fx-sink { 0% { transform: translateY(0); } 100% { transform: translateY(3px); } }
    @keyframes -global-fx-shake { 0%, 100% { transform: translateX(0); } 50% { transform: translateX(1px); } }
    @keyframes -global-fx-glow { 0%, 100% { opacity: 0.6; } 50% { opacity: 1; } }
    @keyframes -global-fx-skew { 0%, 100% { transform: skewX(-8deg); } 50% { transform: skewX(-4deg); } }
    @keyframes -global-fx-pulse { 0%, 100% { transform: scale(1); } 50% { transform: scale(1.08); } }
    .capture { position: absolute; inset: 0; pointer-events: auto; cursor: crosshair; touch-action: none; }
    .tools {
        position: absolute; left: 8px; bottom: 8px; display: flex; align-items: center; gap: 4px; pointer-events: auto;
        padding: 3px; border-radius: var(--r-lg); background: rgba(0, 0, 0, 0.45); backdrop-filter: blur(6px); z-index: 2;
    }
    .cform { display: flex; align-items: center; gap: 4px; }
    .cin { width: 220px; height: 28px; padding: 0 8px; border-radius: var(--r-md); border: 1px solid rgba(255, 255, 255, 0.2); background: rgba(0, 0, 0, 0.4); color: #fff; font-size: var(--fs-sm); }
    .ctone { height: 28px; border-radius: var(--r-md); border: 1px solid rgba(255, 255, 255, 0.2); background: rgba(0, 0, 0, 0.4); color: #fff; font-size: var(--fs-sm); }
    .csend { width: 28px; height: 28px; display: grid; place-items: center; border: none; border-radius: var(--r-md); background: var(--accent); color: var(--accent-ink); cursor: pointer; }
</style>
