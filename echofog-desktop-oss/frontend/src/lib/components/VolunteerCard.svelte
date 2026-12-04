<script>
  // The voluntary mail server (protocol 2): off by default, offered only after a passed self-check.
  import { onMount } from 'svelte';
  import { App, errText } from '../api.js';
  import { t, lang } from '../i18n/index.js';
  import Icon from './ui/Icon.svelte';
  import Button from './ui/Button.svelte';
  import { checkLines, showToggle } from '../volunteer.js';

  let st = null; // GetVolunteer
  let alwaysOn = false;
  let diskMB = 0;
  let trafficMB = 0;
  let busy = '';
  let error = '';

  $: lines = checkLines(st);
  $: until = st?.drainUntil ? new Date(st.drainUntil * 1000).toLocaleDateString($lang || 'en') : '';

  function take(next) {
    st = next;
    alwaysOn = !!next.alwaysOn;
    diskMB = next.diskMB;
    trafficMB = next.trafficMB;
  }

  async function run(what, call) {
    if (busy) return;
    busy = what;
    error = '';
    try {
      take(await call());
    } catch (err) {
      error = errText(err);
    } finally {
      busy = '';
    }
  }

  const check = () => run('check', () => App.CheckVolunteer(alwaysOn));
  const flip = (e) => {
    const on = e.currentTarget.checked;
    e.currentTarget.checked = !!st.enabled; // the switch shows what is set, not what was asked
    run('set', () => App.SetVolunteer(on, Number(diskMB) || 0, Number(trafficMB) || 0));
  };

  onMount(async () => {
    try { take(await App.GetVolunteer()); } catch (_) { /* a platform without the role: no card */ }
  });
</script>

{#if st && st.protocol === 2}
  <div class="card stack">
    <div class="card-head">
      <span class="ico"><Icon name="signal" size={19} /></span>
      <div class="grow">
        <h2>{$t('volunteer.title')}</h2>
        <p class="small muted">{$t('volunteer.hint')}</p>
      </div>
    </div>
    {#if !st.published}<p class="small warn">{$t('volunteer.unpublished')}</p>{/if}
    {#if until}<p class="small muted" role="status">{$t('volunteer.draining', { date: until })}</p>{/if}

    {#if !st.enabled}
      <label class="check"><input type="checkbox" bind:checked={alwaysOn} disabled={!!busy} /><span>{$t('volunteer.alwaysOn')}</span></label>
      <div><Button on:click={check} disabled={!!busy}>{busy === 'check' ? $t('volunteer.checking') : $t('volunteer.check')}</Button></div>
    {/if}
    {#if lines.length}
      <ul class="steps">
        {#each lines as l (l.id)}<li class:no={!l.ok}><span aria-hidden="true">{l.ok ? '✓' : '✗'}</span> {$t(l.key, { n: st.retryMinutes })}</li>{/each}
      </ul>
      <p class="small" role="status">{$t(st.offer ? 'volunteer.passed' : 'volunteer.failed')}</p>
    {/if}

    {#if showToggle(st)}
      <div class="caps">
        <label class="small muted">{$t('volunteer.disk')}<input type="number" min="50" max="20000" bind:value={diskMB} disabled={!!busy || st.enabled} /></label>
        <label class="small muted">{$t('volunteer.traffic')}<input type="number" min="100" max="200000" bind:value={trafficMB} disabled={!!busy || st.enabled} /></label>
      </div>
      <label class="check"><input type="checkbox" role="switch" checked={st.enabled} disabled={!!busy} on:change={flip} /><span>{$t('volunteer.switch')}</span></label>
      <p class="small faint">{$t('volunteer.switchHint')}</p>
    {/if}
    {#if error}<p class="small error" role="alert">{error}</p>{/if}
  </div>
{/if}

<style>
  .check { display: flex; align-items: center; gap: 10px; font-weight: 600; cursor: pointer; }
  .check input { width: auto; }
  .steps { list-style: none; padding: 0; margin: 0; display: grid; gap: 4px; font-size: 0.9em; }
  .steps li.no { color: var(--danger-fg); }
  .caps { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; }
  .caps label { display: grid; gap: 4px; }
</style>
