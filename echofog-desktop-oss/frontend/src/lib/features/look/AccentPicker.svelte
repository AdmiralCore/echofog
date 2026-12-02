<script>
  /**
   * The own accent colour: three sliders in two modes (Hue, or RGB), the hex field, the line rgb(...), "as in the theme".
   * The tracks are painted from the colour as it moves. One variable is the whole choice (stores/accent.js).
   */
  import { t } from '../../i18n/index.js';
  import Tabs from '../../components/ui/Tabs.svelte';
  import Button from '../../components/ui/Button.svelte';
  import { accent } from '../../stores/accent.js';
  import { skin } from '../../stores/skin.js';
  import { resolvedTheme } from '../../stores/theme.js';
  import { themeAccent, channels, fromChannel, parseHex, hex2rgb, rgb2hsl } from '../../accentpicker.js';

  const uid = Math.random().toString(36).slice(2, 7);
  let mode = 'hsl';
  let hexText = '';
  let editing = false;

  let base = $accent || themeAccent($skin, $resolvedTheme);
  let hsl = rgb2hsl(hex2rgb(base));
  let lastHex = base;
  $: base = $accent || themeAccent($skin, $resolvedTheme);
  $: if (base !== lastHex) { hsl = rgb2hsl(hex2rgb(base)); lastHex = base; } // the colour changed from outside: the hue is read anew
  $: rgb = hex2rgb(base);
  $: chs = channels(mode, hsl, rgb);
  $: if (!editing) hexText = base;

  function move(i, value) {
    const r = fromChannel(mode, i, +value, hsl, rgb);
    hsl = r.hsl;
    lastHex = r.hex;
    accent.set(r.hex);
  }
  function typed() {
    const h = parseHex(hexText);
    if (h) accent.set(h);
  }
</script>

<section class="acc" aria-labelledby="acc-{uid}">
  <div class="head">
    <h3 id="acc-{uid}">{$t('look.accent.title')}</h3>
    <Tabs variant="segment" label={$t('look.accent.mode')} bind:value={mode} items={[{ id: 'hsl', label: $t('look.accent.hsl') }, { id: 'rgb', label: $t('look.accent.rgb') }]} />
  </div>
  {#each chs as c, i (mode + c.key)}
    <div class="sl">
      <label for="sl-{uid}-{c.key}">{$t('look.ch.' + c.key)}</label>
      <input id="sl-{uid}-{c.key}" type="range" min="0" max={c.max} value={c.value} style="--trk:{c.track}" on:input={(e) => move(i, e.currentTarget.value)} />
      <output for="sl-{uid}-{c.key}">{c.value}{c.unit}</output>
    </div>
  {/each}
  <div class="row">
    <i class="swatch" style="background:{base}" aria-hidden="true"></i>
    <input class="hex" maxlength="7" spellcheck="false" autocomplete="off" aria-label={$t('look.accent.hex')} bind:value={hexText}
      on:focus={() => (editing = true)} on:blur={() => { editing = false; hexText = base; }} on:input={typed} />
    <span class="rgbtxt">rgb({rgb.join(', ')})</span>
    <Button variant="ghost" size="sm" disabled={!$accent} on:click={() => accent.set('')}>{$t('look.accent.reset')}</Button>
  </div>
  <p class="small muted">{$t('look.accent.hint')}</p>
</section>

<style>
  .acc { display: flex; flex-direction: column; gap: var(--sp-2); margin-top: var(--sp-4); padding-top: var(--sp-3); border-top: 1px solid var(--border); }
  .head { display: flex; align-items: center; justify-content: space-between; gap: var(--sp-2); flex-wrap: wrap; }
  h3 { font-size: var(--fs-md); }
  .sl { display: grid; grid-template-columns: 92px 1fr 44px; align-items: center; gap: var(--sp-2); font-size: var(--fs-sm); }
  .sl label { color: var(--muted); }
  .sl output { text-align: right; color: var(--muted); font-variant-numeric: tabular-nums; }
  input[type="range"] { -webkit-appearance: none; appearance: none; width: 100%; height: 10px; margin: 0; padding: 0; border-radius: var(--r-pill); background: var(--trk); border: 1px solid var(--border-strong); }
  input[type="range"]::-webkit-slider-thumb { -webkit-appearance: none; width: 16px; height: 16px; border-radius: 50%; background: var(--surface-1); border: 2px solid var(--text); box-shadow: var(--shadow-sm); }
  input[type="range"]::-moz-range-thumb { width: 12px; height: 12px; border-radius: 50%; background: var(--surface-1); border: 2px solid var(--text); box-shadow: var(--shadow-sm); }
  input[type="range"]:focus-visible { outline: 2px solid var(--accent-ring); outline-offset: 3px; }
  .row { display: flex; align-items: center; gap: var(--sp-2); flex-wrap: wrap; }
  .swatch { width: 28px; height: 28px; flex: none; border-radius: var(--r-md); border: 1px solid var(--border-strong); }
  .hex { width: 88px; font-family: var(--mono); }
  .rgbtxt { color: var(--muted); font-size: var(--fs-xs); font-family: var(--mono); flex: 1; min-width: 0; white-space: nowrap; }
</style>
