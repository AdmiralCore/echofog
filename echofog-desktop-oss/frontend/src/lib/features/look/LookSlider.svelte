<script>
  /** A labelled slider with the value beside it. `text` replaces the number (e.g. "as in the theme" at the start of the range). */
  import { createEventDispatcher } from 'svelte';

  export let label = '';
  export let value = 0;
  export let min = 0;
  export let max = 100;
  export let step = 1;
  export let unit = '';
  export let text = '';

  const dispatch = createEventDispatcher();
  const uid = Math.random().toString(36).slice(2, 7);
</script>

<div class="sl">
  <label for="ls-{uid}">{label}</label>
  <input id="ls-{uid}" type="range" {min} {max} {step} {value} on:input={(e) => dispatch('input', +e.currentTarget.value)} />
  <output for="ls-{uid}">{text || value + unit}</output>
</div>

<style>
  .sl { display: grid; grid-template-columns: 120px 1fr 56px; align-items: center; gap: var(--sp-2); font-size: var(--fs-sm); }
  .sl label { color: var(--muted); }
  .sl output { text-align: right; color: var(--muted); font-variant-numeric: tabular-nums; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  input[type="range"] { -webkit-appearance: none; appearance: none; width: 100%; height: 6px; margin: 0; padding: 0; border-radius: var(--r-pill); background: var(--surface-3); border: 1px solid var(--border-strong); }
  input[type="range"]::-webkit-slider-thumb { -webkit-appearance: none; width: 16px; height: 16px; border-radius: 50%; background: var(--accent); border: 2px solid var(--surface-1); box-shadow: var(--shadow-sm); }
  input[type="range"]::-moz-range-thumb { width: 12px; height: 12px; border-radius: 50%; background: var(--accent); border: 2px solid var(--surface-1); box-shadow: var(--shadow-sm); }
  input[type="range"]:focus-visible { outline: 2px solid var(--accent-ring); outline-offset: 3px; }
</style>
