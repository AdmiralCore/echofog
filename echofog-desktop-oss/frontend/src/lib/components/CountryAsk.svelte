<script>
  // "Which country are you in?": asked once for a profile whose country is neither chosen nor found.
  // The region of the system is only a suggestion; what the person confirms is saved as their own
  // choice. "Later" closes it for this profile and leaves the banner on the main screen.
  import { App, errText } from '../api.js';
  import { COUNTRY_CODES, createAsk } from '../country.js';
  import { needCountry, countryStatus, refreshCountry } from '../stores/country.js';
  import { profile } from '../stores/session.js';
  import { t, lang } from '../i18n/index.js';
  import Sheet from './ui/Sheet.svelte';
  import Button from './ui/Button.svelte';
  import Select from './ui/Select.svelte';

  const KEY = 'echofog.countryAsked.';
  const askedFor = (name) => {
    try { return localStorage.getItem(KEY + name) === '1'; } catch (_) { return false; }
  };
  const markAsked = (name) => {
    try { localStorage.setItem(KEY + name, '1'); } catch (_) { /* private mode: asked again next start */ }
  };

  let closed = false;
  let value = '';
  let from = ''; // where the field's start is from: 'core' (the node's suggestion), 'system' (the language) or ''
  let busy = false;
  let error = '';
  const locales = typeof navigator !== 'undefined' ? navigator.languages || [navigator.language] : [];

  // the suggestion of the node may arrive after the question is open; what the person picked stays
  const ask = createAsk(locales);
  $: ({ value, from } = ask.update($countryStatus));

  $: open = $needCountry && !closed && !askedFor($profile);
  $: names = new Intl.DisplayNames([$lang || 'en'], { type: 'region' });
  $: options = [{ value: '', label: '—' }].concat(
    COUNTRY_CODES.map((cc) => ({ value: cc, label: `${cc} — ${names.of(cc) || cc}` })).sort((a, b) => a.label.localeCompare(b.label)),
  );

  function later() {
    markAsked($profile);
    closed = true;
  }

  async function confirm() {
    if (!value || busy) return;
    busy = true;
    error = '';
    try {
      await App.SetCountry(value);
      markAsked($profile);
      closed = true;
      await refreshCountry();
    } catch (err) {
      error = errText(err);
    } finally {
      busy = false;
    }
  }
</script>

{#if open}
  <Sheet title={$t('country.ask.title')} hint={$t('country.ask.text')} width={460} on:close={later}>
    <Select label={$t('country.ask.label')} bind:value {options} on:change={(e) => ({ value, from } = ask.pick(e.currentTarget.value))} />
    {#if from === 'core'}<p class="small muted">{$t('country.ask.hintCore')}</p>
    {:else if from === 'system'}<p class="small muted">{$t('country.ask.hint')}</p>{/if}
    {#if error}<p class="small error" role="alert">{error}</p>{/if}
    <svelte:fragment slot="footer">
      <span class="grow"></span>
      <Button on:click={later}>{$t('country.ask.later')}</Button>
      <Button variant="primary" on:click={confirm} disabled={busy || !value}>{$t('country.ask.ok')}</Button>
    </svelte:fragment>
  </Sheet>
{/if}
