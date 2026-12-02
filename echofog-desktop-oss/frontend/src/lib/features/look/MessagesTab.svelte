<script>
  /** The tab "Messages": layout of the feed, where own messages stand, what is shown, shape, font, size, colours and density. */
  import { t } from '../../i18n/index.js';
  import Tabs from '../../components/ui/Tabs.svelte';
  import Toggle from '../../components/ui/Toggle.svelte';
  import Select from '../../components/ui/Select.svelte';
  import Button from '../../components/ui/Button.svelte';
  import LookSlider from './LookSlider.svelte';
  import { feedPref } from '../../stores/feed.js';
  import { look, resetLook, withRadius, FONTS } from '../../stores/look.js';

  const set = (patch) => look.update((l) => ({ ...l, ...patch }));

  // the colour field needs a hex: the colour of the theme is read from the page when there is no own one
  function pageHex(name) {
    try {
      const probe = document.createElement('i');
      probe.style.color = `var(${name})`;
      (document.querySelector('.chat-screen') || document.body).append(probe);
      const c = getComputedStyle(probe).color;
      probe.remove();
      const m = (c.match(/[\d.]+/g) || []).slice(0, 3).map(Number);
      if (m.length < 3) return '#888888';
      const k = /^color\(/.test(c) ? 255 : 1;
      return '#' + m.map((v) => Math.round(v * k).toString(16).padStart(2, '0')).join('');
    } catch (_) {
      return '#888888';
    }
  }

  $: inHex = $look.inCol || pageHex('--bubble-in');
  $: outHex = $look.outCol || pageHex('--bubble-out');
  $: fonts = Object.keys(FONTS).map((id) => ({ value: id, label: $t('look.font.' + id) }));
  $: compact = $feedPref === 'compact';
  const SIZE_MIN = 11; // the first step of the slider is "as in the theme"
</script>

<div class="msgs">
  <section>
    <h3>{$t('look.layout.title')}</h3>
    <Tabs variant="segment" label={$t('look.layout.title')} bind:value={$feedPref}
      items={[{ id: 'auto', label: $t('look.layout.auto') }, { id: 'bubbles', label: $t('look.layout.bubbles') }, { id: 'cards', label: $t('look.layout.cards') }, { id: 'compact', label: $t('look.layout.compact') }]} />
  </section>

  <section>
    <h3>{$t('look.side.title')}</h3>
    <Tabs variant="segment" label={$t('look.side.title')} value={$look.side} on:change={(e) => set({ side: e.detail })}
      items={[{ id: 'right', label: $t('look.side.right') }, { id: 'left', label: $t('look.side.left') }]} />
    <LookSlider label={$t('look.gap')} min={0} max={24} unit=" px" value={$look.gap} on:input={(e) => set({ gap: e.detail })} />
  </section>

  <section>
    <h3>{$t('look.show.title')}</h3>
    <Toggle label={$t('look.show.avatars')} checked={$look.avatars} on:change={(e) => set({ avatars: e.detail })} />
    <Toggle label={$t('look.show.names')} checked={$look.names} on:change={(e) => set({ names: e.detail })} />
    <Toggle label={$t('look.show.time')} checked={$look.time} on:change={(e) => set({ time: e.detail })} />
  </section>

  <section>
    <h3>{$t('look.shape.title')}</h3>
    <Tabs variant="segment" label={$t('look.shape.title')} value={$look.shape} on:change={(e) => set({ shape: e.detail })}
      items={[{ id: 'theme', label: $t('look.shape.theme') }, { id: 'round', label: $t('look.shape.round') }, { id: 'drop', label: $t('look.shape.drop') }, { id: 'cut', label: $t('look.shape.cut') }]} />
    <LookSlider label={$t('look.radius')} min={0} max={26} unit=" px" value={$look.radius} on:input={(e) => look.update((l) => withRadius(l, e.detail))} />
  </section>

  <section>
    <h3>{$t('look.font.title')}</h3>
    <Select label={$t('look.font.title')} value={$look.font} options={fonts} on:change={(e) => set({ font: e.currentTarget.value })} />
    <LookSlider label={$t('look.size')} min={SIZE_MIN} max={22} unit=" px" text={$look.size === 0 ? $t('look.size.theme') : ''} value={$look.size === 0 ? SIZE_MIN : $look.size}
      on:input={(e) => set({ size: e.detail <= SIZE_MIN ? 0 : e.detail })} />
  </section>

  <section class:off={compact}>
    <h3>{$t('look.col.title')}</h3>
    <div class="col">
      <label for="col-in">{$t('look.col.in')}</label>
      <input id="col-in" type="color" value={inHex} on:input={(e) => set({ inCol: e.currentTarget.value })} />
      <Button variant="ghost" size="sm" disabled={!$look.inCol} on:click={() => set({ inCol: '' })}>{$t('look.col.reset')}</Button>
    </div>
    <div class="col">
      <label for="col-out">{$t('look.col.out')}</label>
      <input id="col-out" type="color" value={outHex} on:input={(e) => set({ outCol: e.currentTarget.value })} />
      <Button variant="ghost" size="sm" disabled={!$look.outCol} on:click={() => set({ outCol: '' })}>{$t('look.col.reset')}</Button>
    </div>
    <LookSlider label={$t('look.op')} min={15} max={100} unit="%" value={$look.op} on:input={(e) => set({ op: e.detail })} />
  </section>

  <Button variant="secondary" size="sm" on:click={resetLook}>{$t('look.reset')}</Button>
</div>

<style>
  .msgs { display: flex; flex-direction: column; gap: var(--sp-3); }
  section { display: flex; flex-direction: column; gap: var(--sp-2); }
  section.off { opacity: 0.5; }
  h3 { font-size: var(--fs-xs); font-weight: var(--fw-medium); color: var(--muted); text-transform: uppercase; letter-spacing: 0.04em; }
  .col { display: flex; align-items: center; gap: var(--sp-2); font-size: var(--fs-sm); }
  .col label { flex: 1; color: var(--muted); }
  .col input[type="color"] { width: 36px; height: 28px; padding: 0; border: 1px solid var(--border-strong); border-radius: var(--r-md); background: none; }
</style>
