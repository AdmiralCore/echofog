<script>
  import { offers } from '../../platform.js';
  import { createEventDispatcher, onMount } from 'svelte';
  import { App } from '../../api.js';
  import { t, lang } from '../../i18n/index.js';
  import { motionReduced, reducedMotionPreferred, reduceMotionPref } from '../../stores/feed.js';
  import { fadeUp } from '../../motion.js';
  import { wrappedResult, wrappedHidden, wrappedLoading, wrappedError, loadWrapped, loadWrappedHidden } from '../../stores/wrapped.js';
  import { GLYPHS, CARD_W, CARD_H, cardOf, cardFileName, itemsOf, periodKeys, periodLabel, loadVoice, minutesFor } from '../../wrapped.js';
  import Modal from '../../components/ui/Modal.svelte';
  import Select from '../../components/ui/Select.svelte';

  /** The recap of a group for a month or a year. It names nobody: the numbers, one sentence each, and "This is
   *  you" on the device of the winner. With reduced motion (or "Animations: off") the same screen is still. */
  export let group = '';
  const dispatch = createEventDispatcher();

  let reduced = false;
  $: reduced = motionReduced(reducedMotionPreferred(), $reduceMotionPref);

  const keys = periodKeys();
  let period = keys[0];
  let savedId = '';
  let cardError = '';
  let savedTimer;

  $: options = keys.map((k) => ({ value: k, label: periodLabel(k, $lang) }));
  $: minutes = $wrappedHidden ? 0 : minutesFor(loadVoice(), group, period);
  $: items = $wrappedResult ? itemsOf($wrappedResult, minutes, $wrappedHidden) : [];

  onMount(async () => {
    await loadWrappedHidden();
    loadWrapped(group, period);
  });

  function pick(e) {
    period = e.currentTarget.value;
    loadWrapped(group, period);
  }

  // Draws only the whitelist of cardOf (wrapped.js): the title, the sentence, the period, one number, one emoji
  // for the meme, the fixed "This is you" line and the footer. Nothing from the log reaches the canvas.
  async function saveCard(item) {
    const c = cardOf(item.id, { ...$wrappedResult, hidden: $wrappedHidden }, minutes, $t, periodLabel(period, $lang));
    const canvas = document.createElement('canvas');
    canvas.width = CARD_W;
    canvas.height = CARD_H;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    const g = ctx.createLinearGradient(0, 0, CARD_W, CARD_H);
    g.addColorStop(0, '#1e1b4b');
    g.addColorStop(1, '#0f172a');
    ctx.fillStyle = g;
    ctx.fillRect(0, 0, CARD_W, CARD_H);
    ctx.textAlign = 'center';
    ctx.fillStyle = '#c7d2fe';
    ctx.font = '600 44px "Segoe UI", system-ui, sans-serif';
    ctx.fillText(c.period, CARD_W / 2, 220);
    ctx.font = '220px "Segoe UI Emoji", "Apple Color Emoji", sans-serif';
    ctx.fillText(c.emoji || GLYPHS[c.item] || '★', CARD_W / 2, 640);
    ctx.fillStyle = '#f8fafc';
    ctx.font = '800 300px "Segoe UI", system-ui, sans-serif';
    ctx.fillText(String(c.value), CARD_W / 2, 1010);
    ctx.font = '700 76px "Segoe UI", system-ui, sans-serif';
    ctx.fillText(c.title, CARD_W / 2, 1180);
    ctx.fillStyle = '#cbd5e1';
    ctx.font = '400 42px "Segoe UI", system-ui, sans-serif';
    let y = 1270;
    for (const line of wrap(ctx, c.line, 860)) {
      ctx.fillText(line, CARD_W / 2, y);
      y += 58;
    }
    if (c.mine) {
      ctx.fillStyle = '#fbbf24';
      ctx.font = '700 52px "Segoe UI", system-ui, sans-serif';
      ctx.fillText($t('wrapped.mine'), CARD_W / 2, 1600);
    }
    ctx.fillStyle = '#94a3b8';
    ctx.font = '400 34px "Segoe UI", system-ui, sans-serif';
    ctx.fillText(c.footer, CARD_W / 2, 1810);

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
      cardError = $t('wrapped.saveFailed');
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
</script>

<Modal wide width={560} label={$t('wrapped.title')} on:close={() => dispatch('close')}>
  <section class="wrapped" aria-label={$t('wrapped.title')}>
    <header>
      <h2>{$t('wrapped.title')}</h2>
      <button class="ghost small" on:click={() => dispatch('close')}>{$t('wrapped.close')}</button>
    </header>
    <p class="small muted">{$t('wrapped.subtitle')}</p>
    <Select label={$t('wrapped.period')} value={period} {options} on:change={pick} />
    {#if $wrappedHidden}<p class="small muted note">{$t('wrapped.hiddenNote')}</p>{/if}

    {#if $wrappedLoading}
      <p class="small muted" role="status">{$t('wrapped.loading')}</p>
    {:else if $wrappedError}
      <p class="small err" role="alert">{$wrappedError}</p>
    {:else if !items.length}
      <p class="small muted">{$t('wrapped.empty')}</p>
    {:else}
      <ul class="cards">
        {#each items as it (it.id)}
          <li class="card" in:fadeUp>
            <span class="glyph" aria-hidden="true">{it.emoji || GLYPHS[it.id]}</span>
            <div class="grow">
              <h3>{$t(`wrapped.${it.id}.title`)}</h3>
              <p class="num">{it.value}</p>
              <p class="small muted">{$t(`wrapped.${it.id}.line`, { n: it.value })}</p>
              {#if it.id === 'voice'}<p class="small faint">{$t('wrapped.thisDevice')}</p>{/if}
              {#if it.mine}<p class="mine">{$t('wrapped.mine')}</p>{/if}
            </div>
            {#if offers('saveCard')}<button class="ghost small" on:click={() => saveCard(it)}>{savedId === it.id ? $t('wrapped.saved') : $t('wrapped.saveCard')}</button>{/if}
          </li>
        {/each}
      </ul>
    {/if}
    {#if cardError}<p class="small err" role="alert">{cardError}</p>{/if}
  </section>
</Modal>

<style>
  .wrapped { display: flex; flex-direction: column; gap: var(--sp-3, 12px); padding: var(--sp-4, 16px); }
  header { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
  h2 { margin: 0; font-size: var(--fs-lg); }
  .cards { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 10px; }
  .card { display: flex; align-items: center; gap: 12px; padding: 12px; border-radius: var(--r-lg, 14px); background: var(--surface-2); border: 1px solid var(--border); }
  .glyph { font-size: 34px; line-height: 1; flex: none; }
  h3 { margin: 0; font-size: var(--fs-md); font-weight: var(--fw-semibold); }
  .num { margin: 0; font-size: 28px; font-weight: var(--fw-bold, 700); line-height: 1.1; }
  .mine { margin: 4px 0 0; font-size: var(--fs-xs); font-weight: var(--fw-semibold); color: var(--accent); }
  .note { padding: 8px 10px; border-radius: var(--r-md); background: var(--surface-2); }
  .err { color: var(--danger, #e5484d); }
  .grow { flex: 1; min-width: 0; }
</style>
