<script>
  /**
   * Settings > Advanced (UI-HIDE-1). The VPN and the wallet are hidden; this card has the switch that shows them again
   * (for testers) and, while the wallet is hidden but holds funds, the item that opens it, so that money is never left
   * without a way out.
   */
  import { App, errText } from '../api.js';
  import { profile } from '../stores/session.js';
  import { t } from '../i18n/index.js';
  import { view } from '../stores/nav.js';
  import { features, saveFeatures, fundsMenuShown, fundsUnknownShown, refreshFunds } from '../features.js';
  import Icon from './ui/Icon.svelte';

  let busy = false;
  let error = '';

  $: on = !!($features.vpn && $features.wallet);
  $: funds = fundsMenuShown($features);
  $: unknown = fundsUnknownShown($features);
  // opening the card asks again (the answer of an earlier start may be old), so money is never left out of sight
  let asked = false;
  $: if (!asked) { asked = true; if (!$features.wallet) refreshFunds(App, $profile, { force: true }); }

  async function flip(e) {
    const want = e.currentTarget.checked;
    busy = true;
    error = '';
    try {
      await saveFeatures(App, want, want);
    } catch (err) {
      error = errText(err);
    } finally {
      busy = false;
    }
  }
  const openWallet = () => view.set('wallet');
</script>

<div class="card stack">
  <div class="card-head">
    <span class="ico"><Icon name="settings" size={19} /></span>
    <div class="grow">
      <h2>{$t('advanced.title')}</h2>
      <p class="small muted">{$t('advanced.hint')}</p>
    </div>
  </div>

  {#if funds}
    <div class="funds" role="status">
      <div class="grow">
        <b>{$t('advanced.walletFunds')}</b>
        <p class="small muted">{$t('advanced.walletFundsHint')}</p>
      </div>
      <button class="primary" on:click={openWallet}>{$t('advanced.walletOpen')}<span class="sr"> · {$t('advanced.walletFunds')}</span></button>
    </div>
  {/if}

  {#if unknown}
    <div class="funds" role="status">
      <div class="grow">
        <b>{$t('advanced.fundsUnknown')}</b>
        <p class="small muted">{$t('advanced.fundsUnknownHint')}</p>
      </div>
      <button on:click={openWallet}>{$t('advanced.walletOpen')}</button>
    </div>
  {/if}

  <label class="check" class:disabled={busy}>
    <input type="checkbox" role="switch" checked={on} disabled={busy} aria-describedby="adv-hint" on:change={flip} />
    <span>{$t('advanced.experimental')}</span>
  </label>
  <p id="adv-hint" class="small muted">{$t('advanced.experimentalHint')}</p>
  {#if error}<p class="small error">{error}</p>{/if}
</div>

<style>
  .check { display: flex; align-items: center; gap: 10px; font-weight: 600; cursor: pointer; }
  .check.disabled { cursor: not-allowed; opacity: 0.7; }
  .check input { width: auto; }
  .funds { display: flex; align-items: center; gap: var(--sp-3); padding: var(--sp-3); border: 1px solid var(--warn-border, var(--border)); border-radius: var(--r-md); background: var(--surface-2); }
  .sr { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); }
</style>
