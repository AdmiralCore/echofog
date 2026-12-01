<script>
    // The one overlay layer over the picture of a stream (MSG-FUN-4, MSG-DANMAKU-1): the scrawls that anybody in the
    // call draws and the running comments. Both are call events (docs/protocol/v2/call-events.md): this layer
    // subscribes to the bus of call events and draws what the node accepted, within the video FRAME (the
    // picture without the black bars), never the window. What it draws at once is bounded; under reduced
    // motion (the system's, or the user's own .still) scrawls are drawn whole and comments stand still.
    import { onMount, onDestroy } from 'svelte';
    import { get } from 'svelte/store';
    import { callBus, boundedPush } from '../../callevents.js';
    import {
        frameRect, pointToFrame, colorCss, segmentAlpha, visiblePoints, createLanes, toneStyle, validComment,
        stillComments, overlayStill, SCRAWL_MAX, DANMAKU_MAX, HUD_TOP,
        smoothPath, taperWidth, toneEffect, previewEffect, commentLetters, createOverlayGuard, wireOverlay, createRunningLimit, SCRAWL_LIFE_MS,
    } from '../../overlay.js';
    import { toneGlyph } from '../../toneglyphs.js';
    import { TONES } from '../../tones.js';
    import { motionReduced, reducedMotionPreferred, reduceMotionPref } from '../../stores/feed.js';
    import { overlayPrefs } from '../../stores/overlay.js';
    import { roomSwitches, sendScrawl, sendComment } from '../../stores/call.store.js';
    import { callService, callState } from '../../services/call.service.js';
    import { t } from '../../i18n/index.js';
    import { log } from '../../uilog.js';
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
    let penWidth = 2; // the stroke's thickness on the wire (the send's width): 1, 2 or 3
    let toneOpen = false; // the tone's list is open (a button shows the current tone's glyph)
    function pickTone(code) { tone = code; toneOpen = false; }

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

    // a handler that throws switches the layer off until the call ends (STREAM-FX-1): cleared, one log line
    const guard = createOverlayGuard({
        callKey: () => get(callState).callId || '',
        log: (m) => log.warn('call', m),
        clear: () => clearAll(),
    });
    function clearAll() {
        segs = [];
        stillList = [];
        stillShown = [];
        if (layer) layer.innerHTML = '';
        if (canvas) canvas.getContext('2d')?.clearRect(0, 0, canvas.width, canvas.height);
    }

    function onScrawl(e) {
        if (!scrawlsOn) return;
        segs = boundedPush(segs, { id: ++seq, at: performance.now(), color: e.color, width: e.width, points: e.points }, SCRAWL_MAX);
        if (!raf) raf = requestAnimationFrame(paint);
    }

    const SPARKS = 12; // at most this many sparks per stroke (STREAM-FX-1)
    // the flames of shout: our own inline SVG drops, four of them, behind the letters (no outside reference)
    const FLAMES = [0, 25, 50, 75].map((x, k) => `<svg class="flame" viewBox="0 0 10 20" style="left:${x}%;--i:${k}" aria-hidden="true"><path d="M5 0C8 6 10 11 10 14a5 5 0 0 1-10 0C0 11 2 6 5 0z" fill="#ff7a00"/><path d="M5 8c2 3 3 5 3 7a3 3 0 0 1-6 0c0-2 1-4 3-7z" fill="#ffe34d"/></svg>`).join('');
    const paint = guard.wrap('paint', paintRaw);
    function paintRaw(now) {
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
            // the fade: sparks rise from the stroke's end, at most SPARKS per stroke, on this canvas only (STREAM-FX-1)
            const fade = (age - (SCRAWL_LIFE_MS - 600)) / 600; // the last 600 ms of its life (overlay.js SCRAWL_FADE_MS)
            if (!still && fade > 0 && fade < 1 && pts.length) {
                const end = pts[pts.length - 1];
                const ex = (end.x / 4095) * w, ey = (end.y / 4095) * h;
                ctx.fillStyle = colorCss(s.color);
                for (let k = 0; k < SPARKS; k++) {
                    const a = (k * 2.399 + s.id) % (Math.PI * 2);
                    const r = fade * 26 * dpr * (0.4 + ((k * 37) % 10) / 14);
                    ctx.globalAlpha = 1 - fade;
                    ctx.beginPath();
                    ctx.arc(ex + Math.cos(a) * r, ey + Math.sin(a) * r - fade * 14 * dpr, Math.max(0.6, pen * 0.35 * (1 - fade)), 0, Math.PI * 2);
                    ctx.fill();
                }
            }
        }
        if (segs.length) raf = requestAnimationFrame(paint);
        else ctx.clearRect(0, 0, w, h);
    }

    // ---- running comments: tracks of the frame, one animation each, never two on top of each other ----
    let lanes = createLanes(1, 1);
    $: lanes = createLanes(rect.w || 1, rect.h || 1, 28, { top: HUD_TOP }); // below the player's HUD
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
        running.push(e);
    }
    const running = createRunningLimit(showRunning);

    // one comment onto a free track; says whether it is on the screen, and calls done when it has left it
    function showRunning(e, done) {
        if (!layer || !rect.w) return false;
        const el = document.createElement('span');
        // the tone's glyph (our own constant SVG), then the text as graphemes, each one animated on its own
        el.className = 'dm' + (still ? '' : ' ' + toneEffect(e.tone));
        const glyph = toneGlyph(e.tone);
        // shout: the flames stand behind the letters of their own line (4 tongues, each with its own phase)
        if (e.tone === 'shout') el.insertAdjacentHTML('afterbegin', FLAMES);
        if (glyph) el.insertAdjacentHTML('beforeend', `<span class="gl g" style="--i:-1">${glyph}</span>`);
        commentLetters(e.text).forEach(({ ch, emoji }, i) => {
            const s = document.createElement('span');
            s.className = emoji ? 'g em' : 'g';
            s.dataset.ch = ch;
            s.style.setProperty('--i', String(i));
            s.textContent = ch;
            el.appendChild(s);
        });
        Object.assign(el.style, toneStyle(e.tone), { visibility: 'hidden' });
        layer.appendChild(el);
        const width = el.offsetWidth;
        const placed = lanes.place({ width, length: Array.from(e.text).length, now: performance.now() });
        if (!placed) { el.remove(); return false; } // no free track: dropped on this screen, not queued
        el.style.top = placed.y + 'px';
        el.style.visibility = 'visible';
        const run = el.animate([{ transform: `translateX(${rect.w}px)` }, { transform: `translateX(${-width}px)` }], { duration: placed.duration * 1000, easing: 'linear', fill: 'forwards' });
        run.onfinish = () => { el.remove(); done(); };
        return true;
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
        sendScrawl(penWidth, send).then((note) => { if (note && !/Слишком часто/.test(note)) callService.notify(note); });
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
        offs.push(...wireOverlay(callBus, guard, { scrawl: onScrawl, danmaku: onDanmaku }));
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
                <div class="tonepick">
                    <button type="button" class="tchip tcur" aria-haspopup="listbox" aria-expanded={toneOpen} aria-label={tone ? $t('chats.tone.' + tone) : '—'} title={tone ? $t('chats.tone.' + tone) : '—'} on:click={() => (toneOpen = !toneOpen)}>
                        {#if tone}<span class="gl g" style="--i:-1">{@html toneGlyph(tone)}</span>{:else}—{/if}
                    </button>
                    {#if toneOpen}
                        <div class="tlist" role="listbox" aria-label={$t('call.ov.tone')}>
                            <button type="button" class="trow" class:on={tone === ''} role="option" aria-selected={tone === ''} on:click={() => pickTone('')}><span class="tname">—</span></button>
                            {#each TONES as code}
                                <button type="button" class="trow" class:on={tone === code} role="option" aria-selected={tone === code} on:click={() => pickTone(code)}>
                                    <span class="gl g" style="--i:-1">{@html toneGlyph(code)}</span>
                                    <span class="tname">{$t('chats.tone.' + code)}</span>
                                    <span class={'pv ' + previewEffect(code, still)}><span class="g" style="--i:0">A</span><span class="g" style="--i:1">a</span></span>
                                </button>
                            {/each}
                        </div>
                    {/if}
                </div>
                <button class="csend" type="submit" aria-label={$t('call.ov.send')}><Icon name="send" size={16} /></button>
            </form>
        {/if}
        {#if drawing && scrawlsOn}
            <div class="widths" role="radiogroup" aria-label="1–3">
                {#each [1, 2, 3] as wd}
                    <button type="button" class="wchip" class:on={penWidth === wd} role="radio" aria-checked={penWidth === wd} aria-label={String(wd)} on:click={() => (penWidth = wd)}>
                        <span class="wdot" style="width:{wd * 3 + 2}px;height:{wd * 3 + 2}px"></span>
                    </button>
                {/each}
            </div>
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
    :global(.ov-root .gl) { display: inline-block; width: 1.1em; height: 1.1em; vertical-align: -0.2em; margin-right: 0.25em; }
    :global(.ov-root .gl svg) { width: 100%; height: 100%; }
    :global(.ov-root .g) { display: inline-block; }
    :global(.ov-root .fx-joy .g) { animation: fx-wave 1.1s ease-in-out infinite; animation-delay: calc(var(--i) * 90ms); }
    /* shout is fire: a yellow-to-red gradient on the letters and flame tongues above them (transform and opacity) */
    :global(.ov-root .dm.fx-shout) { isolation: isolate; }
    :global(.ov-root .fx-shout .g:not(.gl):not(.em)) { background: linear-gradient(#ffe34d, #ff3b00); -webkit-background-clip: text; background-clip: text; color: transparent; text-shadow: none; }
    /* the edge is a still copy of the letter behind its gradient: a light outline with a dark shadow around, no filter */
    :global(.ov-root .fx-shout .g:not(.gl):not(.em)) { position: relative; }
    :global(.ov-root .fx-shout .g:not(.gl):not(.em)::before) { content: attr(data-ch); position: absolute; left: 0; top: 0; z-index: -1; color: #fff3c4; -webkit-text-stroke: 3px #fff3c4; text-shadow: 0 0 4px rgba(0, 0, 0, 0.95), 0 2px 6px rgba(0, 0, 0, 0.9); }
    :global(.ov-root .flame) { position: absolute; bottom: 0; width: 0.3em; height: 0.6em; z-index: -1; transform-origin: bottom center; animation: fx-tongue 0.5s ease-in-out infinite alternate; animation-delay: calc(var(--i) * -0.13s); pointer-events: none; }
    :global(.ov-root .tonepick) { position: relative; display: inline-flex; }
    :global(.ov-root .tcur) { min-width: 30px; justify-content: center; }
    :global(.ov-root .tlist) { position: absolute; left: 0; bottom: 100%; margin-bottom: 6px; display: flex; flex-direction: column; gap: 2px; padding: 4px; min-width: 190px; border-radius: var(--r-md); background: rgba(12, 14, 18, 0.92); box-shadow: var(--shadow-lg); z-index: 3; }
    :global(.ov-root .trow) { display: flex; align-items: center; gap: 8px; height: 26px; padding: 0 8px; border: none; border-radius: var(--r-sm); background: transparent; color: #fff; font-size: var(--fs-sm); cursor: pointer; text-align: left; }
    :global(.ov-root .trow:hover), :global(.ov-root .trow.on) { background: rgba(255, 255, 255, 0.12); }
    :global(.ov-root .trow .tname) { flex: 1; white-space: nowrap; }
    :global(.ov-root .trow .gl) { width: 16px; height: 16px; margin-right: 0; }
    :global(.ov-root .trow .pv) { font-size: var(--fs-2xs); opacity: 0.85; }
    :global(.ov-root .tonelist) { display: flex; flex-wrap: wrap; gap: 4px; max-width: 340px; }
    :global(.ov-root .tchip) { display: inline-flex; align-items: center; gap: 4px; height: 26px; padding: 0 6px; border-radius: var(--r-md); border: 1px solid rgba(255, 255, 255, 0.2); background: rgba(0, 0, 0, 0.4); color: #fff; font-size: var(--fs-xs); cursor: pointer; }
    :global(.ov-root .tchip.on) { border-color: var(--accent); background: rgba(255, 255, 255, 0.15); }
    :global(.ov-root .tchip .gl) { width: 14px; height: 14px; margin-right: 0; }
    :global(.ov-root .pv) { position: relative; display: inline-block; font-weight: 700; }
    :global(.ov-root .widths) { display: flex; gap: 4px; }
    :global(.ov-root .wchip) { width: 26px; height: 26px; display: grid; place-items: center; border-radius: var(--r-md); border: 1px solid rgba(255, 255, 255, 0.2); background: rgba(0, 0, 0, 0.4); cursor: pointer; }
    :global(.ov-root .wchip.on) { border-color: var(--accent); }
    :global(.ov-root .wdot) { display: block; border-radius: 50%; background: #fff; }
    @keyframes -global-fx-tongue { 0% { transform: scaleY(0.72); opacity: 0.75; } 100% { transform: scaleY(1.06); opacity: 1; } }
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
