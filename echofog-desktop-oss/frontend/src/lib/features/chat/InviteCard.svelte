<script>
  /** A group invitation posted in a chat, as a card: the group's name (signed by its creator, read
   *  from the invitation alone, nothing fetched), how many it names and its term. Joining is not
   *  done here: the button opens the usual "Open a link" window, which asks first. */
  import { App, copy } from '../../api.js';
  import { openLinkDialog } from '../../links.js';
  import { chats, openChat } from '../../stores/chats.js';
  import { t, intlLocale } from '../../i18n/index.js';
  import Avatar from '../../components/ui/Avatar.svelte';
  import Icon from '../../components/ui/Icon.svelte';

  export let link; // the invitation, as fromWebLink gives it
  export let mine = false;
  export let shown = false; // the card has read the invitation and stands on screen

  let info = null;
  $: read(link);
  $: shown = !!info;
  async function read(l) {
    info = null;
    if (!l) return;
    try {
      const p = await App.InspectGroupInvite(l);
      if (l === link) info = p;
    } catch (_) { /* not one we can read: the text stays a plain link */ }
  }
  $: joined = info && (info.joined || $chats.some((c) => c.groupId === info.groupId));
  let copied = false;
  async function copyLink() {
    copied = await copy(link);
    setTimeout(() => (copied = false), 1500);
  }
  $: when = info?.exp ? new Date(info.exp * 1000).toLocaleDateString(intlLocale(), { day: '2-digit', month: '2-digit' }) : '';
</script>

{#if info && mine}
  <!-- one's own invitation is a service line, not a card -->
  <p class="sent small"><Icon name="users" size={13} /> {$t('chats.invCard.sent', { name: info.title })}</p>
{:else if info}
  <div class="inv" class:mine>
    <div class="top">
      <Avatar id={'g:' + info.groupId} name={info.title} size={42} />
      <div class="what">
        <span class="eyebrow">{$t('chats.invCard.' + info.kind)}</span>
        <b class="title" title={info.title}>{info.title}</b>
        <span class="sub">
          {#if info.members}{$t('chats.members', { n: info.members })}{/if}
          {#if info.approval}{info.members ? ' · ' : ''}{$t('chats.inv.withApproval')}{/if}
          {#if info.expired}{' · '}{$t('chats.invCard.expired')}{:else if when}{' · '}{$t('chats.invCard.until', { when })}{/if}
        </span>
      </div>
    </div>
    {#if joined}
      <button class="small with-icon" on:click={() => openChat('g:' + info.groupId)}><Icon name="message" size={14} /> {$t('chats.invCard.open')}</button>
    {:else if !mine}
      <button class="primary small with-icon" disabled={info.expired} on:click={() => openLinkDialog(link)}><Icon name="users" size={14} /> {$t('chats.invCard.join')}</button>
    {/if}
    <button class="ghost small" on:click={copyLink}>{copied ? $t('chats.linkCard.copied') : $t('chats.linkCard.copy')}</button>
  </div>
{/if}

<style>
  .inv {
    display: flex; flex-direction: column; gap: 10px; margin-top: 8px; padding: 12px; min-width: min(260px, 60vw); max-width: min(340px, 100%);
    border-radius: var(--r-xl); background: var(--surface-2); border: 1px solid var(--border);
  }
  .top { display: flex; gap: 10px; align-items: center; }
  .what { min-width: 0; display: flex; flex-direction: column; gap: 1px; }
  .eyebrow { font-size: 11px; font-weight: 650; letter-spacing: 0.03em; text-transform: uppercase; color: var(--accent); }
  .title { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .sub { font-size: 12px; color: var(--muted); }
  .inv button { align-self: flex-start; }
  .sent { display: flex; align-items: center; gap: 6px; margin: 6px 0 0; color: var(--muted); }
  @media (max-width: 600px) { .inv button { min-height: 44px; } }
</style>
