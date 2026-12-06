<script>
  /** A contact link or a join link posted in a chat, as a card: who it names (the name the link carries, or a short
   *  id) and a button. The button opens the usual "Open a link" window, which asks first. */
  import { openCard } from '../../linkcards.js';
  import { copy } from '../../api.js';
  import { t } from '../../i18n/index.js';
  import Avatar from '../../components/ui/Avatar.svelte';
  import Icon from '../../components/ui/Icon.svelte';

  export let card; // { kind: 'contact' | 'join', link, name, id }
  export let mine = false;

  let copied = false;
  async function copyLink() {
    copied = await copy(card.link);
    setTimeout(() => (copied = false), 1500);
  }
</script>

<div class="lc" class:mine>
  <div class="top">
    <Avatar id={'l:' + (card.id || card.link.length)} name={card.name || card.id || '?'} size={42} />
    <div class="what">
      <span class="eyebrow">{$t('chats.linkCard.' + card.kind)}</span>
      <b class="title" title={card.name || card.id}>{card.name || card.id || '…'}</b>
      {#if card.name && card.id}<span class="sub">{card.id}</span>{/if}
    </div>
  </div>
  <div class="acts">
    {#if !mine}
      <button class="primary small with-icon" on:click={() => openCard(card)}><Icon name={card.kind === 'contact' ? 'users' : 'link'} size={14} /> {$t(card.kind === 'contact' ? 'chats.linkCard.add' : 'chats.linkCard.open')}</button>
    {/if}
    <button class="ghost small" on:click={copyLink}>{copied ? $t('chats.linkCard.copied') : $t('chats.linkCard.copy')}</button>
  </div>
</div>

<style>
  .lc {
    display: flex; flex-direction: column; gap: 10px; margin-top: 8px; padding: 12px; min-width: min(260px, 60vw); max-width: min(340px, 100%);
    border-radius: var(--r-xl); background: var(--surface-2); border: 1px solid var(--border);
  }
  .top { display: flex; gap: 10px; align-items: center; }
  .what { min-width: 0; display: flex; flex-direction: column; gap: 1px; }
  .eyebrow { font-size: 11px; font-weight: 650; letter-spacing: 0.03em; text-transform: uppercase; color: var(--accent); }
  .title { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .sub { font-size: 12px; color: var(--muted); font-family: var(--font-mono, monospace); }
  .acts { display: flex; gap: 8px; flex-wrap: wrap; }
  /* a thumb needs room: the buttons are at least 44 px high on a narrow screen */
  @media (max-width: 600px) { .acts button { min-height: 44px; } }
</style>
