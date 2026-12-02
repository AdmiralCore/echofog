<script>
  /** The tab "Themes": the grid of cards by group, and the accent colour under it. The cards are one stop of Tab (the one that is on) and the arrows move between them. */
  import { tick } from 'svelte';
  import { t } from '../../i18n/index.js';
  import { SKIN_GROUPS } from '../../skins.js';
  import { cardsOfGroup, activeCard, pickCard } from '../../skinchoice.js';
  import { skin } from '../../stores/skin.js';
  import { theme } from '../../stores/theme.js';
  import AccentPicker from './AccentPicker.svelte';

  $: on = activeCard($skin, $theme);
  $: flat = SKIN_GROUPS.flatMap((g) => cardsOfGroup(g));
  $: stop = flat.some((c) => c.id === on) ? on : flat[0] && flat[0].id;

  async function key(e, id) {
    const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[e.key];
    const edge = e.key === 'Home' ? 0 : e.key === 'End' ? flat.length - 1 : -1;
    if (!step && edge < 0) return;
    e.preventDefault();
    const i = flat.findIndex((c) => c.id === id);
    const next = flat[edge >= 0 ? edge : (i + step + flat.length) % flat.length];
    pickCard(next.id, { skin, theme });
    const group = e.currentTarget && e.currentTarget.closest ? e.currentTarget.closest('[role="radiogroup"]') : null;
    await tick();
    const el = group && group.querySelector ? group.querySelector('[data-card="' + next.id + '"]') : null;
    if (el && el.focus) el.focus();
  }
</script>

<div class="themes" role="radiogroup" aria-label={$t('look.tab.themes')}>
  {#each SKIN_GROUPS as g}
    <h3 class="grp">{$t('look.group.' + g)}</h3>
    <div class="grid">
      {#each cardsOfGroup(g) as c (c.id)}
        <button type="button" class="card" title={$t('look.skin.' + c.id)} class:on={on === c.id} role="radio" aria-checked={on === c.id} tabindex={stop === c.id ? 0 : -1} data-card={c.id} on:keydown={(e) => key(e, c.id)} on:click={() => pickCard(c.id, { skin, theme })}>
          <span class="pv" style={c.preview.bg ? `background:${c.preview.bg}` : ''} aria-hidden="true">
            {#each c.preview.p as col}<i style="background:{col}"></i>{/each}
            <u style="background:{c.preview.a}"></u>
          </span>
          <span class="name">{$t('look.skin.' + c.id)}</span>
        </button>
      {/each}
    </div>
  {/each}
</div>

<AccentPicker />

<style>
  .grp { margin: var(--sp-3) 0 var(--sp-2); font-size: var(--fs-xs); font-weight: var(--fw-medium); color: var(--muted); text-transform: uppercase; letter-spacing: 0.04em; }
  .grp:first-child { margin-top: 0; }
  .grid { display: grid; grid-template-columns: repeat(3, 1fr); gap: var(--sp-2); }
  .card {
    display: flex; flex-direction: column; gap: 6px; padding: 6px; border-radius: var(--r-lg); background: var(--surface-2);
    border: 1px solid var(--border); color: var(--text); font-size: var(--fs-xs); text-align: left; min-width: 0;
  }
  .card:hover { border-color: var(--border-strong); background: var(--surface-2); }
  .card.on { border-color: var(--accent); box-shadow: 0 0 0 1px var(--accent); }
  .card:focus-visible { outline: 2px solid var(--accent-ring); outline-offset: 1px; }
  .pv { position: relative; display: grid; grid-template-columns: 22% 1fr 1fr; height: 38px; border-radius: var(--r-md); overflow: hidden; border: 1px solid var(--border); background-size: cover; }
  .pv i { display: block; }
  .pv u { position: absolute; right: 5px; bottom: 5px; width: 10px; height: 10px; border-radius: 50%; border: 1px solid var(--border-strong); }
  .name { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; padding: 0 2px; }
</style>
