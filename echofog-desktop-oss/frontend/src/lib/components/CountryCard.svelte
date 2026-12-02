<script>
  // Which country the route policy assumes (V2-FIELD-1). Automatic takes it from the public
  // address (GeoIP); "Do not specify" keeps the strictest row; a country is the user's own answer.
  import { onMount } from 'svelte';
  import { App, errText } from '../api.js';
  import { t, lang } from '../i18n/index.js';
  import Icon from './ui/Icon.svelte';
  import { COUNTRY_CODES as CODES, countryLines } from '../country.js';
  import { refreshCountry } from '../stores/country.js';

  let st = null; // { protocol, code, source, detected }
  let busy = false;
  let saved = false;
  let error = '';
  let select;

  $: lines = countryLines(st);
  $: names = new Intl.DisplayNames([$lang || 'en'], { type: 'region' });
  $: options = CODES.map((cc) => ({ cc, name: names.of(cc) || cc }))
    .sort((a, b) => a.name.localeCompare(b.name));

  async function load() {
    try {
      st = await App.GetCountry();
    } catch (err) {
      error = errText(err);
    }
  }

  async function pick(value) {
    if (busy || value === (st?.code || '')) return;
    busy = true;
    saved = false;
    error = '';
    try {
      await App.SetCountry(value);
      saved = true;
      await load();
      await refreshCountry(); // the banner on the main screen follows the choice
    } catch (err) {
      error = errText(err);
      // the list shows what is set, not what was refused
      if (select) select.value = st?.code || '';
    } finally {
      busy = false;
    }
  }

  onMount(load);
</script>

{#if st && st.protocol === 2}
  <div class="card stack" id="country-card">
    <div class="card-head">
      <span class="ico"><Icon name="globe" size={19} /></span>
      <div class="grow">
        <h2>{$t('country.title')}</h2>
        <p class="small muted">{$t('country.hint')}</p>
      </div>
    </div>
    {#if st.source === 'unknown' && !st.code}
      <p class="small warn" role="status">{$t('country.unknown')}</p>
    {/if}
    <label class="small muted" for="country-select">{$t('country.label')}</label>
    <select bind:this={select} id="country-select" class="country" value={st.code || ''} disabled={busy} on:change={(e) => pick(e.currentTarget.value)}>
      <option value="">{$t('country.auto')}</option>
      <option value="none">{$t('country.none')}</option>
      {#each options as o}
        <option value={o.cc}>{o.cc} — {o.name}</option>
      {/each}
    </select>
    <p class="small muted">{lines.auto ? $t('country.autoIs', { code: lines.auto }) : $t('country.autoUnknown')}</p>
    {#if lines.chosen === 'none'}
      <p class="small muted">{$t('country.selected', { code: $t('country.none') })}</p>
    {:else if lines.chosen}
      <p class="small muted">{$t('country.selected', { code: lines.chosen })}</p>
    {/if}
    {#if saved}<p class="small ok" role="status">{$t('country.saved')}</p>{/if}
    {#if error}<p class="small error" role="alert">{error}</p>{/if}
  </div>
{/if}

<style>
  .country {
    width: 100%; padding: 9px 11px; border: 1px solid var(--border-strong); border-radius: var(--r-md);
    background: var(--surface-2); color: var(--text); font: inherit;
  }
  .country:disabled { opacity: .6; }
</style>
