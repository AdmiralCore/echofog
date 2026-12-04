<script>
  /**
   * The panel "Appearance": over the chat, without a veil, so that a change is seen at once. Esc closes it; the focus goes
   * to its title bar when it opens and back to the button that opened it when it closes. The tabs are components of their own
   * (ThemesTab, later the message look and the windows), each its own file.
   */
  import { backLayer } from '../../back.js';
  import { onMount, onDestroy } from 'svelte';
  import IconButton from '../../components/ui/IconButton.svelte';
  import Tabs from '../../components/ui/Tabs.svelte';
  import { t } from '../../i18n/index.js';
  import { slideX } from '../../motion.js';
  import { lookTab, closeLook, LOOK_TABS } from '../../stores/lookpanel.js';
  import ThemesTab from './ThemesTab.svelte';
  import FxToggle from '../../components/FxToggle.svelte';
  import MessagesTab from './MessagesTab.svelte';
  import WindowsTab from './WindowsTab.svelte';
  import PresetBar from './PresetBar.svelte';
  import Button from '../../components/ui/Button.svelte';
  import { groupLookActive, editOwnLook } from '../../stores/grouplook.js';

  let panel;
  let opener;

  function onKey(e) {
    if (e.key !== 'Escape' || e.defaultPrevented) return;
    e.preventDefault();
    e.stopPropagation(); // the key closes the panel and nothing under it
    closeLook();
  }

  onMount(() => {
    opener = document.activeElement;
    panel?.querySelector('[data-first]')?.focus();
    window.addEventListener('keydown', onKey, true);
  });
  onDestroy(() => {
    window.removeEventListener('keydown', onKey, true);
    if (opener && opener.focus && document.contains(opener)) opener.focus();
  });

  $: items = LOOK_TABS.map((id) => ({ id, label: $t('look.tab.' + id) }));

  const back = backLayer(closeLook);
  back.set(true);
  onDestroy(back.destroy);
</script>

<aside class="look" role="dialog" aria-label={$t('look.title')} bind:this={panel} transition:slideX={{ x: 24 }}>
  <header>
    <h2 class="grow" data-first tabindex="-1">{$t('look.title')}</h2>
    <IconButton icon="close" label={$t('common.close') + ' · Esc'} size="sm" on:click={closeLook} />
  </header>
  {#if items.length > 1}
    <Tabs variant="segment" label={$t('look.tabs')} items={items} bind:value={$lookTab} />
  {/if}
  {#if $groupLookActive}
    <div class="glnote" role="status">
      <span class="small">{$t('look.group.active')}</span>
      <Button size="sm" on:click={editOwnLook}>{$t('look.group.editOwn')}</Button>
    </div>
  {/if}
  <div class="body" inert={$groupLookActive || undefined}>
    <PresetBar />
    {#if $lookTab === 'themes'}<ThemesTab /><div class="fx"><FxToggle /></div>{:else if $lookTab === 'messages'}<MessagesTab />{:else if $lookTab === 'windows'}<WindowsTab />{/if}
  </div>
</aside>

<style>
  .look {
    position: fixed; top: var(--sp-3); right: var(--sp-3); bottom: var(--sp-3); z-index: var(--z-menu);
    width: min(360px, calc(100vw - 2 * var(--sp-3))); display: flex; flex-direction: column; gap: var(--sp-3); padding: var(--sp-4);
    background: var(--surface-1); color: var(--text); border: 1px solid var(--border-strong); border-radius: var(--r-xl); box-shadow: var(--shadow-xl);
  }
  header { display: flex; align-items: center; gap: var(--sp-2); }
  .glnote { display: flex; align-items: center; gap: var(--sp-2); justify-content: space-between; padding: var(--sp-2) var(--sp-3); border: 1px solid var(--border-strong); border-radius: var(--r-md); }
  .fx { margin-top: var(--sp-3); }
  h2 { font-size: var(--fs-lg); line-height: var(--lh-lg); outline: none; }
  .body { flex: 1; min-height: 0; overflow-y: auto; overflow-x: hidden; margin: 0 calc(-1 * var(--sp-2)); padding: 0 var(--sp-2); }
</style>
