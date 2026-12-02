<script>
  /** The tab "Windows and background": a colour or a picture for the whole window and for each of the three windows, dimming, blur, panel density, floating windows. */
  import { t } from '../../i18n/index.js';
  import Tabs from '../../components/ui/Tabs.svelte';
  import Toggle from '../../components/ui/Toggle.svelte';
  import Button from '../../components/ui/Button.svelte';
  import LookSlider from './LookSlider.svelte';
  import ScenePreview from './ScenePreview.svelte';
  import { SCENES } from '../../shaders.js';
  import { zones, setZonePart, setZoneColor, setZoneImage, setZoneVideo, setZoneScene, clearZone, resetZones } from '../../stores/zones.js';

  let sel = 'all';
  let peek = ''; // the scene under the pointer or the focus: the preview shows it
  let fileEl;
  let videoEl;
  let failed = ''; // '' | 'image' | 'size' | 'format' | 'play'

  $: z = $zones.zones[sel];
  $: items = [
    { id: 'all', label: $t('look.zone.all') }, { id: 'rail', label: $t('look.zone.rail') },
    { id: 'list', label: $t('look.zone.list') }, { id: 'chat', label: $t('look.zone.chat') },
  ];

  async function picked(e) {
    const f = e.currentTarget.files && e.currentTarget.files[0];
    e.currentTarget.value = '';
    if (!f) return;
    failed = '';
    try { await setZoneImage(sel, f); } catch (_) { failed = 'image'; }
  }

  async function pickedVideo(e) {
    const f = e.currentTarget.files && e.currentTarget.files[0];
    e.currentTarget.value = '';
    if (!f) return;
    failed = '';
    try { await setZoneVideo(sel, f); } catch (err) { failed = ['size', 'format', 'play'].includes(err && err.message) ? err.message : 'image'; }
  }
</script>

<div class="win">
  <section>
    <Tabs variant="segment" label={$t('look.zone.title')} bind:value={sel} {items} />
    <p class="state small muted">{$t('look.bg.state.' + z.type)}{z.name ? ' · ' + z.name : ''}</p>
    <div class="row">
      <label for="zcol">{$t('look.bg.color')}</label>
      <input id="zcol" type="color" value={z.color} on:input={(e) => setZoneColor(sel, e.currentTarget.value)} />
      <Button variant="secondary" size="sm" on:click={() => fileEl.click()}>{$t('look.bg.pick')}</Button>
      <Button variant="secondary" size="sm" on:click={() => videoEl.click()}>{$t('look.bg.pickVideo')}</Button>
      <Button variant="ghost" size="sm" disabled={z.type === 'theme'} on:click={() => clearZone(sel)}>{$t('look.bg.theme')}</Button>
    </div>
    <input class="file" type="file" accept="image/*" bind:this={fileEl} on:change={picked} tabindex="-1" aria-hidden="true" />
    <input class="file" type="file" accept="video/mp4,video/webm" bind:this={videoEl} on:change={pickedVideo} tabindex="-1" aria-hidden="true" />
    {#if failed}
      <p class="small err" role="alert">{failed === 'size' ? $t('look.bg.errorSize') : failed === 'format' ? $t('look.bg.errorFormat') : failed === 'play' ? $t('look.bg.errorPlay') : $t('look.bg.error')}</p>
    {/if}
    <LookSlider label={$t('look.bg.dim')} min={0} max={80} unit="%" value={z.dim} on:input={(e) => setZonePart(sel, { dim: e.detail })} />
    <LookSlider label={$t('look.bg.blur')} min={0} max={30} unit=" px" value={z.blur} on:input={(e) => setZonePart(sel, { blur: e.detail })} />
  </section>

  <section>
    <h3>{$t('look.scene.title')}</h3>
    <ScenePreview scene={peek || (z.type === 'scene' ? z.scene : '')} />
    <div class="gal" role="radiogroup" aria-label={$t('look.scene.title')}>
      {#each SCENES as s (s.id)}
        <button type="button" class="sc" role="radio" aria-checked={z.type === 'scene' && z.scene === s.id} class:on={z.type === 'scene' && z.scene === s.id}
          on:click={() => setZoneScene(sel, s.id)} on:mouseenter={() => (peek = s.id)} on:mouseleave={() => (peek = '')} on:focus={() => (peek = s.id)} on:blur={() => (peek = '')}>{$t('look.scene.' + s.id)}</button>
      {/each}
    </div>
    <Toggle label={$t('look.scene.anim')} checked={$zones.anim} on:change={(e) => zones.update((v) => ({ ...v, anim: e.detail }))} />
  </section>

  <section>
    <h3>{$t('look.pane.title')}</h3>
    <LookSlider label={$t('look.pane.op')} min={20} max={100} unit="%" value={$zones.paneOp} on:input={(e) => zones.update((v) => ({ ...v, paneOp: e.detail }))} />
    <LookSlider label={$t('look.pane.blur')} min={0} max={30} unit=" px" value={$zones.paneBlur} on:input={(e) => zones.update((v) => ({ ...v, paneBlur: e.detail }))} />
    <p class="small muted">{$t('look.pane.hint')}</p>
  </section>

  <section>
    <Toggle label={$t('look.float')} checked={$zones.float} on:change={(e) => zones.update((v) => ({ ...v, float: e.detail }))} />
    <LookSlider label={$t('look.winr')} min={0} max={26} unit=" px" value={$zones.winR} on:input={(e) => zones.update((v) => ({ ...v, winR: e.detail, float: true }))} />
  </section>

  <Button variant="secondary" size="sm" on:click={resetZones}>{$t('look.zones.reset')}</Button>
</div>

<style>
  .win { display: flex; flex-direction: column; gap: var(--sp-3); }
  section { display: flex; flex-direction: column; gap: var(--sp-2); }
  h3 { font-size: var(--fs-xs); font-weight: var(--fw-medium); color: var(--muted); text-transform: uppercase; letter-spacing: 0.04em; }
  .row { display: flex; align-items: center; gap: var(--sp-2); font-size: var(--fs-sm); flex-wrap: wrap; }
  .row label { color: var(--muted); }
  .row input[type="color"] { width: 36px; height: 28px; padding: 0; border: 1px solid var(--border-strong); border-radius: var(--r-md); background: none; }
  .gal { display: grid; grid-template-columns: repeat(3, 1fr); gap: var(--sp-1); }
  .sc { padding: 6px; border-radius: var(--r-md); background: var(--surface-2); border: 1px solid var(--border); color: var(--text); font-size: var(--fs-xs); text-align: center; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .sc:hover { border-color: var(--border-strong); }
  .sc.on { border-color: var(--accent); box-shadow: 0 0 0 1px var(--accent); }
  .sc:focus-visible { outline: 2px solid var(--accent-ring); outline-offset: 1px; }
  .file { display: none; }
  .err { color: var(--danger); }
</style>
