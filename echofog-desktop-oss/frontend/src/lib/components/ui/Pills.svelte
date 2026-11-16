<script>
  /** A choice among a few options as pills (a role, a term): the chosen one stands out, a role
   *  carries its color as a dot. */
  import { slideIndicator } from '../../motion.js';

  export let items = []; // [{ value, label, color, hint }]  color: a CSS color or ''
  export let value;
  export let label = '';
</script>

<div class="pills" role="radiogroup" aria-label={label} use:slideIndicator={{ active: 'button.on', cls: 'pill-on', key: value }}>
  {#each items as it (it.value)}
    <button type="button" role="radio" aria-checked={value === it.value} class:on={value === it.value} title={it.hint || ''}
      on:click={() => (value = it.value)}>
      {#if it.color}<span class="dot" style="background:{it.color}"></span>{/if}{it.label}
    </button>
  {/each}
</div>

<style>
  .pills { display: flex; flex-wrap: wrap; gap: 6px; position: relative; }
  .pills button {
    display: inline-flex; align-items: center; gap: 6px; height: var(--ctl-sm); padding: 0 12px; border-radius: var(--r-pill);
    font-size: var(--fs-sm); font-weight: var(--fw-medium); background: var(--raised); border: 1px solid var(--line-soft); color: var(--muted);
    transition: background var(--dur), color var(--dur), border-color var(--dur); position: relative; z-index: 1;
  }
  .pills button:hover:not(.on):not(:disabled) { color: var(--text); background: var(--hover); border-color: var(--line); }
  .pills button.on { border-color: transparent; color: var(--accent-fg); }
  /* motion-1b */
  :global(.pill-on) { border-radius: var(--r-pill); background: var(--accent-soft); border: 1px solid var(--accent); box-sizing: border-box; }
  /* /motion-1b */
  .dot { width: 8px; height: 8px; border-radius: 50%; flex: none; box-shadow: 0 0 0 2px var(--hover); }
</style>
