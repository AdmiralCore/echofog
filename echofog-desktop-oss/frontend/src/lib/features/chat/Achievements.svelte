<script>
  import { backLayer } from '../../back.js';
  import { offers } from '../../platform.js';
  import { createEventDispatcher, onMount, tick, onDestroy } from 'svelte';
  import { App } from '../../api.js';
  import { t } from '../../i18n/index.js';
  import { motionReduced, reducedMotionPreferred, reduceMotionPref } from '../../stores/feed.js';
  import { achievements, achievementsHidden, achievementsError, achievementsLoading, loadAchievements } from '../../stores/achievements.js';
  import { GLYPHS, cardOf, cardFileName, confettiPieces } from '../../achievements.js';
  import Icon from '../../components/ui/Icon.svelte';

  /** The full-screen list of achievements. Opening counts the log again and plays the confirmation;
   *  with reduced motion the same screen is still, without falling pieces. */
  const dispatch = createEventDispatcher();
  export let reduced = false;
  $: reduced = motionReduced(reducedMotionPreferred(), $reduceMotionPref);

  let close;
  let savedId = '';
  let cardError = '';
  let savedTimer;
  $: personal = $achievements.filter((a) => a.kind === 'personal');
  $: shared = $achievements.filter((a) => a.kind === 'shared');
  $: pieces = confettiPieces(reduced);

  onMount(async () => {
    loadAchievements();
    await tick();
    close?.focus();
  });

  function closeScreen() {
    dispatch('close');
  }

  function pct(item) {
    if (!item.goal) return item.unlocked ? 100 : 0;
    return Math.max(0, Math.min(100, Math.round((item.progress / item.goal) * 100)));
  }

  function onKey(e) {
    if (e.key === 'Escape') closeScreen();
  }

  // Draws only the whitelist of cardOf: title, rule, progress, fixed footer. Nothing from the log
  // (no conversation, person, file or id) ever reaches the canvas; see achievements.js.
  async function saveCard(item) {
    const c = cardOf(item, $t);
    const canvas = document.createElement('canvas');
    canvas.width = 1080;
    canvas.height = 1350;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    const g = ctx.createLinearGradient(0, 0, 1080, 1350);
    g.addColorStop(0, '#111827');
    g.addColorStop(1, '#1f2937');
    ctx.fillStyle = g;
    ctx.fillRect(0, 0, 1080, 1350);
    ctx.textAlign = 'center';
    ctx.fillStyle = '#f8fafc';
    ctx.font = '160px "Segoe UI Emoji", "Apple Color Emoji", sans-serif';
    ctx.fillText(c.glyph, 540, 430);
    ctx.font = '700 64px "Segoe UI", system-ui, sans-serif';
    ctx.fillText(c.title, 540, 600);
    ctx.fillStyle = '#cbd5e1';
    ctx.font = '400 34px "Segoe UI", system-ui, sans-serif';
    let y = 680;
    for (const line of wrap(ctx, c.hint, 800)) {
      ctx.fillText(line, 540, y);
      y += 48;
    }
    const barY = 860;
    ctx.fillStyle = '#334155';
    ctx.fillRect(180, barY, 720, 20);
    ctx.fillStyle = '#38bdf8';
    ctx.fillRect(180, barY, (720 * pct(item)) / 100, 20);
    ctx.fillStyle = '#e2e8f0';
    ctx.font = '600 32px "Segoe UI", system-ui, sans-serif';
    ctx.fillText(c.progress, 540, barY + 80);
    ctx.fillStyle = '#94a3b8';
    ctx.font = '400 26px "Segoe UI", system-ui, sans-serif';
    ctx.fillText(c.footer, 540, 1260);

    const dataUrl = canvas.toDataURL('image/png');
    const base64 = String(dataUrl).split(',')[1] || '';
    try {
      if (window.go?.main?.App?.SaveAchievementCard && base64) {
        await App.SaveAchievementCard(cardFileName(), base64);
      } else {
        const a = document.createElement('a');
        a.href = dataUrl;
        a.download = cardFileName();
        a.click();
      }
      cardError = '';
      savedId = item.id;
      clearTimeout(savedTimer);
      savedTimer = setTimeout(() => (savedId = ''), 1600);
    } catch (err) {
      cardError = $t('ach.saveFailed');
    }
  }
  function wrap(ctx, text, maxWidth) {
    const words = String(text).split(/\s+/);
    const lines = [];
    let line = '';
    for (const word of words) {
      const next = line ? `${line} ${word}` : word;
      if (ctx.measureText(next).width > maxWidth && line) {
        lines.push(line);
        line = word;
      } else {
        line = next;
      }
    }
    if (line) lines.push(line);
    return lines;
  }

  const back = backLayer(closeScreen);
  back.set(true);
  onDestroy(back.destroy);
</script>

<svelte:window on:keydown={onKey} />

<div class="screen" class:still={reduced} role="dialog" aria-modal="true" aria-label={$t('ach.title')}>
  <div class="confetti" aria-hidden="true">
    {#each pieces as p, i (i)}
      <span class="bit" style="left:{p.x}%; --delay:{p.delay}s; --dur:{p.duration}s; --drift:{p.drift}px; --rot:{p.rotate}deg; width:{p.size}px; height:{p.size * 1.6}px; background:{p.color};"></span>
    {/each}
  </div>

  <header>
    <div class="grow">
      <h2>{$t('ach.title')}</h2>
      <p class="small">{$t('ach.subtitle')}</p>
    </div>
    <button class="icon" bind:this={close} aria-label={$t('ach.close')} title={$t('ach.close')} on:click={closeScreen}>
      <Icon name="close" size={20} />
    </button>
  </header>

  <div class="body">
    {#if $achievementsLoading}<p class="muted">…</p>{/if}
    {#if $achievementsError}<p class="error small" role="alert">{$achievementsError}</p>{/if}
    {#if cardError}<p class="error small" role="alert">{cardError}</p>{/if}
    {#if !$achievementsLoading && !$achievements.length}
      <p class="note">{$t('ach.none')}</p>
    {/if}

    {#if $achievementsHidden}
      <p class="note">{$t('ach.hidden')}</p>
    {:else}
      <h3>{$t('ach.personal')}</h3>
      <div class="grid">
        {#each personal as a (a.id)}
          <article class="acard" class:on={a.unlocked}>
            <div class="glyph" aria-hidden="true">{GLYPHS[a.id] || '★'}</div>
            <div class="grow">
              <h4>{$t(`ach.${a.id}.title`)}</h4>
              <p class="small muted">{$t(`ach.${a.id}.hint`)}</p>
              <div class="bar"><span style:width={pct(a) + '%'}></span></div>
              <p class="small state">{a.unlocked ? $t('ach.unlocked') : $t('ach.progress', { done: a.progress, goal: a.goal })}</p>
            </div>
            {#if a.unlocked}
              {#if offers('saveCard')}<button class="small" on:click={() => saveCard(a)}>{savedId === a.id ? $t('ach.saved') : $t('ach.saveCard')}</button>{/if}
            {/if}
          </article>
        {/each}
      </div>
    {/if}

    <h3>{$t('ach.shared')}</h3>
    <div class="grid">
      {#each shared as a (a.id)}
        <article class="acard" class:on={a.unlocked}>
          <div class="glyph" aria-hidden="true">{GLYPHS[a.id] || '★'}</div>
          <div class="grow">
            <h4>{$t(`ach.${a.id}.title`)}</h4>
            <p class="small muted">{$t(`ach.${a.id}.hint`)}</p>
            <div class="bar"><span style:width={pct(a) + '%'}></span></div>
            <p class="small state">{a.unlocked ? $t('ach.unlocked') : $t('ach.progress', { done: a.progress, goal: a.goal })}</p>
          </div>
          {#if a.unlocked}
            {#if offers('saveCard')}<button class="small" on:click={() => saveCard(a)}>{savedId === a.id ? $t('ach.saved') : $t('ach.saveCard')}</button>{/if}
          {/if}
        </article>
      {/each}
    </div>

    <p class="small muted foot">{$t('ach.recomputeHint')}</p>
  </div>
</div>

<style>
  .screen { position: fixed; inset: 0; z-index: 80; display: flex; flex-direction: column; color: var(--text);
    background: radial-gradient(1200px 700px at 50% -10%, color-mix(in srgb, var(--accent) 22%, transparent), transparent 70%), var(--surface-0);
    animation: ach-in 240ms var(--ease); }
  .screen.still { animation: none; }
  header { display: flex; align-items: flex-start; gap: 12px; padding: 22px 26px 10px; }
  header h2 { margin: 0; font-size: var(--fs-xl); }
  header p { margin: 2px 0 0; color: var(--muted); max-width: 720px; }
  .body { overflow: auto; padding: 10px 26px 30px; }
  .body h3 { margin: 18px 0 8px; font-size: var(--fs-md); color: var(--muted); text-transform: uppercase; letter-spacing: .06em; }
  .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(320px, 1fr)); gap: 12px; }
  .acard { display: flex; align-items: flex-start; gap: 12px; padding: 14px; border: 1px solid var(--border);
    border-radius: var(--r-lg); background: var(--surface-1); opacity: .72; }
  .acard.on { opacity: 1; border-color: color-mix(in srgb, var(--accent) 45%, var(--border)); }
  .glyph { font-size: 34px; line-height: 1; filter: grayscale(1); }
  .acard.on .glyph { filter: none; }
  .acard h4 { margin: 0 0 4px; font-size: var(--fs-md); }
  .acard p { margin: 0 0 8px; }
  .bar { height: 8px; border-radius: 6px; background: var(--surface-3); overflow: hidden; }
  .bar span { display: block; height: 100%; background: var(--accent); border-radius: 6px; transition: width var(--dur) var(--ease); }
  .screen.still .bar span { transition: none; }
  .state { margin: 6px 0 0; color: var(--muted); }
  .note { padding: 12px 14px; border: 1px dashed var(--border-strong); border-radius: var(--r-lg); color: var(--muted); }
  .foot { margin-top: 18px; }
  .confetti { position: absolute; inset: 0; overflow: hidden; pointer-events: none; }
  .bit { position: absolute; top: -16px; border-radius: 2px; animation: fall var(--dur) var(--delay) linear forwards; }
  .screen.still .bit { display: none; }
  @keyframes fall {
    from { transform: translate3d(0, -10vh, 0) rotate(0); opacity: 1; }
    to { transform: translate3d(var(--drift), 110vh, 0) rotate(var(--rot)); opacity: .9; }
  }
  @keyframes ach-in { from { opacity: 0; transform: scale(.985); } to { opacity: 1; transform: none; } }
  @media (prefers-reduced-motion: reduce) {
    .screen, .bar span { animation: none; transition: none; }
    .bit { display: none; }
  }
</style>
