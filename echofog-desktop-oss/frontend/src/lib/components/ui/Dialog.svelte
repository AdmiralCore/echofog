<script>
  // The one dialog the app shows for confirmations (see stores/dialog.js). Enter confirms,
  // Escape or a click outside cancels; focus starts on the safe answer for destructive actions.
  import { backLayer } from '../../back.js';
  import { tick, onDestroy } from 'svelte';
  import { veil, popOrigin, anchorNow } from '../../motion.js';
  import { dialog, answer } from '../../stores/dialog.js';
  import Icon from './Icon.svelte';

  let okBtn;
  let cancelBtn;

  $: if ($dialog) focusFirst($dialog.danger);
  async function focusFirst(danger) {
    await tick();
    (danger ? cancelBtn : okBtn)?.focus();
  }

  function onKey(e) {
    if (!$dialog) return;
    if (e.key === 'Escape') { e.preventDefault(); answer(false); }
    if (e.key === 'Enter' && document.activeElement !== cancelBtn) { e.preventDefault(); answer(true); }
  }

  const back = backLayer(() => answer(false));
  $: back.set(!!$dialog);
  onDestroy(back.destroy);
</script>

<svelte:window on:keydown={onKey} />

{#if $dialog}
  <!-- svelte-ignore a11y-click-events-have-key-events a11y-no-static-element-interactions -->
  <div class="backdrop" in:veil on:click|self={() => answer(false)}>
    <div class="dlg" role="alertdialog" aria-modal="true" aria-labelledby="dlg-msg" in:popOrigin={{ anchor: anchorNow() }}>
      <div class="head">
        <span class="ico" class:danger={$dialog.danger}><Icon name={$dialog.danger ? 'trash' : 'info'} size={18} /></span>
        <div class="text">
          {#if $dialog.title}<h3>{$dialog.title}</h3>{/if}
          <p id="dlg-msg">{$dialog.message}</p>
        </div>
      </div>
      <div class="actions">
        <button bind:this={cancelBtn} class="ghost" on:click={() => answer(false)}>{$dialog.cancel}</button>
        <button bind:this={okBtn} class={$dialog.danger ? 'danger' : 'primary'} on:click={() => answer(true)}>{$dialog.confirm}</button>
      </div>
    </div>
  </div>
{/if}

<style>
  .backdrop {
    position: fixed; inset: 0; z-index: var(--z-dialog); display: grid; place-items: center; padding: 16px;
    background: var(--scrim);
  }
  .dlg {
    width: min(440px, 100%); padding: 22px; border-radius: var(--r-xl);
    background: var(--surface-1); border: 1px solid var(--border-strong);
    box-shadow: var(--shadow-xl);
    display: flex; flex-direction: column; gap: 18px;
  }
  .head { display: flex; gap: 14px; align-items: flex-start; }
  .ico {
    width: 36px; height: 36px; flex: none; border-radius: var(--r-lg); display: grid; place-items: center;
    background: var(--accent-soft); color: var(--accent-fg);
  }
  .ico.danger { background: var(--danger-soft); color: var(--danger-fg); }
  .text { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
  h3 { margin: 0; font-size: var(--fs-lg); line-height: var(--lh-lg); }
  p { margin: 0; font-size: var(--fs-md); line-height: var(--lh-md); color: var(--text); white-space: pre-line; word-break: break-word; }
  .actions { display: flex; justify-content: flex-end; gap: 8px; }
  .actions button { min-width: 88px; height: var(--ctl-md); padding: 0 var(--sp-4); }
  .ghost { background: var(--raised); color: var(--text); border: 1px solid var(--line-soft); }
  .danger { background: var(--danger); color: var(--danger-ink); border: none; }
  .danger:hover:not(:disabled) { filter: brightness(1.08); background: var(--danger); }
</style>
