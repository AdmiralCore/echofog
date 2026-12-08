<script>
  /**
   * "Find friends on this network" (auto-lan.md section 8): one switch. It is off and cannot be turned on while
   * anonymous mode is on, with the reason beside it. It applies at once, no restart.
   */
  import { onMount } from 'svelte';
  import { errText } from '../api.js';
  import { t } from '../i18n/index.js';
  import { lan, refreshLan, setLanOn, lanMarkable, lanChecked } from '../stores/lan.js';
  import Icon from './ui/Icon.svelte';

  let busy = false;
  let error = '';

  $: l = $lan;
  $: locked = !!l.locked || l.state === 'locked';
  $: checked = lanChecked(l);
  $: stateKey = locked ? 'locked' : l.state === 'unavailable' ? 'unavailable' : checked ? 'on' : lanMarkable(l) ? 'off' : 'unmarkable';

  async function flip(e) {
    const want = e.currentTarget.checked;
    busy = true;
    error = '';
    try {
      await setLanOn(want);
    } catch (err) {
      error = errText(err);
      await refreshLan();
    } finally {
      busy = false;
    }
  }
  onMount(refreshLan);
</script>

<div class="card stack">
  <div class="card-head">
    <span class="ico" class:on={l.state === 'on'}><Icon name="signal" size={19} /></span>
    <div class="grow">
      <h2>{$t('lan.title')}</h2>
      <p class="small muted">{$t('lan.hint')}</p>
    </div>
  </div>

  <label class="check" class:disabled={!lanMarkable(l) || busy}>
    <input type="checkbox" role="switch" checked={checked} disabled={!lanMarkable(l) || busy} aria-describedby="lan-state" on:change={flip} />
    <span>{$t('lan.switch')}</span>
  </label>
  <p id="lan-state" class="small muted" class:warn={locked}>
    {locked ? $t('lan.locked.' + (l.locked || 'anonymous')) : $t('lan.state.' + stateKey)}
  </p>
  {#if l.temporary && !locked}<p class="small faint">{$t('lan.temporary')}</p>{/if}
  <p class="small faint">{$t('lan.public')}</p>
  {#if error}<p class="small error">{error}</p>{/if}
</div>

<style>
  .check { display: flex; align-items: center; gap: 10px; font-weight: 600; cursor: pointer; }
  .check.disabled { cursor: not-allowed; opacity: 0.7; }
  .check input { width: auto; }
  .ico.on { color: var(--ok-fg); }
  .warn { color: var(--warn-fg); }
</style>
