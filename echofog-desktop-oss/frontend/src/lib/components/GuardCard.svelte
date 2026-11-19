<script>
  /**
   * How this app joins the EchoFog network. In guard mode it goes through a few camouflaged guard
   * servers instead of dialing the mesh itself, so its address is not spread around. On by default.
   * This does not change the VPN exit (that is on the Proxy page); it is about how the app itself
   * talks to the network.
   */
  import { onMount, onDestroy } from 'svelte';
  import { App, errText } from '../api.js';
  import { short } from '../format.js';
  import { t } from '../i18n/index.js';
  import { features } from '../features.js';
  import Icon from './ui/Icon.svelte';
  import { protocolRunning } from './call/protocol.js';

  let st = { mode: 'auto', active: false, connected: 0, wanted: 0, guards: [], pinned: [] };
  // 1 or 2 once the core has answered; null while unknown, so the v1-only controls stay shut
  let proto = null;
  let v1 = false;
  let v2 = false;
  let error = '';
  let busy = false;
  let timer;
  let pinEntry = '';
  let pinBusy = false;
  let pinError = '';

  $: v1 = proto === 1;
  $: v2 = proto === 2;

  async function checkProtocol() {
    proto = (await protocolRunning()) || null;
  }

  async function load() {
    try { st = await App.GetGuardStatus(); error = ''; } catch (_) { /* node not started */ }
  }

  async function setMode(mode) {
    if (busy || !v1 || mode === st.mode) return;
    busy = true;
    error = '';
    try {
      await App.SetGuardMode(mode);
      await load();
    } catch (err) {
      error = errText(err);
    } finally {
      busy = false;
    }
  }

  async function pin() {
    const entry = pinEntry.trim();
    if (pinBusy || !v1 || !entry) return;
    pinBusy = true;
    pinError = '';
    try {
      await App.PinGuard(entry);
      pinEntry = '';
      await load();
    } catch (err) {
      pinError = errText(err);
    } finally {
      pinBusy = false;
    }
  }

  async function unpin(p) {
    if (pinBusy || !v1) return;
    pinBusy = true;
    pinError = '';
    try {
      await App.UnpinGuard(p.link || (p.addr + '/' + p.peerId));
      await load();
    } catch (err) {
      pinError = errText(err);
    } finally {
      pinBusy = false;
    }
  }

  onMount(async () => {
    await checkProtocol();
    load();
    timer = setInterval(() => {
      if (!proto) checkProtocol(); // the read is retried after a refusal, never remembered
      load();
    }, 4000);
  });
  onDestroy(() => clearInterval(timer));

  const MODES = ['auto', 'on', 'off'];
</script>

<div class="card stack">
  <div class="card-head">
    <span class="ico"><Icon name="shield" size={19} /></span>
    <div class="grow">
      <h2>{$t('guard.title')}</h2>
      <p class="small muted">{$t('guard.hint')}</p>
    </div>
  </div>
  {#if error}<p class="small error">{error}</p>{/if}
  {#if v2}<p class="small muted">{$t('call.v2Guard')}</p>{/if}

  <div class="modes" role="radiogroup" aria-label={$t('guard.title')}>
    {#each MODES as m}
      <button class="mode" class:sel={st.mode === m} role="radio" aria-checked={st.mode === m}
              disabled={busy || !v1} title={v2 ? $t('call.v2Guard') : undefined} on:click={() => setMode(m)}>
        <span class="name">{$t('guard.mode.' + m)}</span>
        <span class="small muted">{$t('guard.mode.' + m + 'Hint')}</span>
      </button>
    {/each}
  </div>

  {#if st.stoodDown}
    <p class="small faint">{$t('guard.stoodDown', { cc: st.country })}</p>
  {/if}
  {#if st.active}
    <div class="status">
      {#if st.connected > 0}
        <span class="dot ok"></span>
        {$t('guard.through', { n: st.connected })}
      {:else}
        <span class="dot wait"></span>
        {$t('guard.connecting')}
      {/if}
      {#if st.mode === 'auto' && st.country}<span class="faint">· {$t('guard.censoring', { cc: st.country })}</span>{/if}
    </div>
    {#if st.guards.length}
      <ul class="guards">
        {#each st.guards as g}
          <li><span class="dot" class:ok={g.connected}></span><span class="mono grow">{short(g.peerId)}</span></li>
        {/each}
      </ul>
    {/if}
  {:else if !st.stoodDown}
    <p class="small muted">{$t('guard.offNote')}</p>
  {/if}

  <div class="pin note">
    <h3 class="small">{$t('guard.pin.title')}</h3>
    <p class="small muted">{$t('guard.pin.hint')}</p>
    {#if st.pinned.length}
      <ul class="pinned">
        {#each st.pinned as p}
          <li>
            <span class="dot" class:ok={st.guards.find((g) => g.peerId === p.peerId && g.connected)}></span>
            <span class="mono grow">{p.addr}</span>
            <button class="link" disabled={pinBusy || !v1} title={v2 ? $t('call.v2Guard') : undefined} on:click={() => unpin(p)}>{$t('guard.pin.remove')}</button>
          </li>
        {/each}
      </ul>
    {/if}
    <div class="pin-add">
      <input type="text" bind:value={pinEntry} placeholder={$t('guard.pin.placeholder')}
             disabled={pinBusy || !v1} title={v2 ? $t('call.v2Guard') : undefined}
             on:keydown={(e) => e.key === 'Enter' && v1 && pin()} />
      <button disabled={pinBusy || !v1 || !pinEntry.trim()} title={v2 ? $t('call.v2Guard') : undefined} on:click={pin}>{$t('guard.pin.add')}</button>
    </div>
    {#if pinError}<p class="small error">{pinError}</p>{/if}
  </div>

  <p class="small muted note">{$t($features.vpn ? 'guard.exitNoteVpn' : 'guard.exitNote')}</p>
</div>

<style>
  .modes { display: grid; gap: 8px; grid-template-columns: repeat(auto-fill, minmax(160px, 1fr)); }
  .mode {
    display: flex; flex-direction: column; gap: 2px; align-items: flex-start;
    padding: 10px 12px; border: 1px solid var(--border-strong); border-radius: var(--r-lg); background: var(--surface-2); white-space: normal; height: auto; font-weight: var(--fw-regular); color: var(--text);
    cursor: pointer; text-align: left;
  }
  .mode.sel { border-color: var(--accent); background: var(--accent-soft); }
  .mode .name { font-weight: 600; }
  .status { display: flex; align-items: center; gap: 8px; }
  .guards { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 4px; }
  .guards li { display: flex; align-items: center; gap: 8px; }
  .dot { width: 8px; height: 8px; border-radius: 50%; background: var(--muted); flex: none; }
  .dot.ok { background: var(--ok); }
  .dot.wait { background: var(--warn); }
  .note { border-top: 1px solid var(--border-strong); padding-top: 8px; }
  .pin h3 { margin: 0 0 2px; font-weight: 600; }
  .pinned { list-style: none; margin: 8px 0; padding: 0; display: flex; flex-direction: column; gap: 4px; }
  .pinned li { display: flex; align-items: center; gap: 8px; }
  .pin-add { display: flex; gap: 8px; margin-top: 8px; }
  .pin-add input { flex: 1 1 auto; min-width: 0; }
  button.link {
    background: none; border: none; color: var(--accent); cursor: pointer; padding: 0;
    font: inherit; flex: none;
  }
  button.link:disabled { opacity: 0.5; cursor: default; }
</style>
