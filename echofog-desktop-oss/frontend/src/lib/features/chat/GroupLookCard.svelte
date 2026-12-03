<script>
  /**
   * "Look of the group" (PRESET-2-UI): who may edit the description picks one of the own presets and publishes it for the group, or
   * withdraws it; every member sees the switch "Show looks of groups" and, when the group has a look, can keep it as an own preset.
   * The look of a group never replaces the own look: it is shown while the group is open (stores/grouplook.js).
   */
  import { onMount } from 'svelte';
  import { t, tr } from '../../i18n/index.js';
  import { toast } from '../../stores/toast.js';
  import { ownPresets, mediaOf } from '../../stores/presets.js';
  import { showGroupLooks, groupLooks, loadGroupLook, publishGroupLook, withdrawGroupLook, saveGroupLookToSelf } from '../../stores/grouplook.js';

  export let conv;

  let pick = '';
  let busy = false;
  $: gid = conv.groupId;
  $: entry = ($groupLooks || {})[gid] || null;
  $: if (!pick && $ownPresets.length) pick = $ownPresets[0].id;

  onMount(() => { if (!($groupLooks || {})[gid]) loadGroupLook(gid); });

  const fail = (e) => toast({ kind: 'error', message: tr('look.group.error') + (e && e.message ? ': ' + e.message : '') });
  async function run(fn) {
    if (busy) return;
    busy = true;
    try { await fn(); } catch (e) { fail(e); } finally { busy = false; }
  }
  const publish = () => run(async () => {
    const own = $ownPresets.find((p) => p.id === pick);
    if (!own) return;
    await publishGroupLook(gid, own.preset, await mediaOf(own));
    await loadGroupLook(gid);
    toast({ kind: 'success', message: tr('look.group.published') });
  });
  const withdraw = () => run(async () => {
    await withdrawGroupLook(gid);
    await loadGroupLook(gid);
    toast({ kind: 'success', message: tr('look.group.withdrawn') });
  });
  const keep = () => run(async () => {
    await saveGroupLookToSelf(gid);
    toast({ kind: 'success', message: tr('look.group.kept') });
  });
</script>

<section class="glook">
  <h4 class="small">{$t('look.group.title')}</h4>
  <label class="row small">
    <input type="checkbox" checked={$showGroupLooks} on:change={(e) => showGroupLooks.set(e.currentTarget.checked)} />
    {$t('look.group.show')}
  </label>
  {#if entry}
    <p class="small muted">{$t('look.group.has', { name: entry.preset.name })}</p>
    <button type="button" class="ghost wide" disabled={busy} on:click={keep}>{$t('look.group.keep')}</button>
  {:else}
    <p class="small faint">{$t('look.group.none')}</p>
  {/if}
  {#if conv.can && conv.can.info}
    {#if $ownPresets.length}
      <select bind:value={pick} aria-label={$t('look.group.pick')}>
        {#each $ownPresets as p (p.id)}<option value={p.id}>{p.preset.name}</option>{/each}
      </select>
      <button type="button" class="ghost wide" disabled={busy || !pick} on:click={publish}>{$t('look.group.publish')}</button>
    {:else}
      <p class="small faint">{$t('look.group.needOwn')}</p>
    {/if}
    {#if entry}<button type="button" class="ghost wide" disabled={busy} on:click={withdraw}>{$t('look.group.withdraw')}</button>{/if}
  {/if}
</section>

<style>
  .glook { display: flex; flex-direction: column; gap: 6px; padding: 8px 0; }
  .row { display: flex; align-items: center; gap: 8px; }
  h4 { margin: 0; }
</style>
