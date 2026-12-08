<script>
  import { offers } from '../../platform.js';
  import { App, errText, copy } from '../../api.js';
  import { fromWebLink, webLinkOf } from '../../links.js';
  import { t, intlLocale } from '../../i18n/index.js';
  import { ask } from '../../stores/dialog.js';
  import { membersVersion, chats } from '../../stores/chats.js';
  import { defaultInviteRole } from './spaceCreate.js';
  import { hexColor } from '../../perms.js';
  import Icon from '../../components/ui/Icon.svelte';
  import Avatar from '../../components/ui/Avatar.svelte';
  import Modal from '../../components/ui/Modal.svelte';
  import Pills from '../../components/ui/Pills.svelte';
  import { onMount } from 'svelte';

  /** A group's invitations in its side panel (ChatInfo). The quick one (GetGroupInvite, a week)
   *  in its https form, which messengers make tappable, and, in a private group, the invitations
   *  made on its log: how long each lets people in, how many, with which role; its maker sees its
   *  link again and anyone may end their own (who manages roles, anybody's). */
  export let conv;
  export let roles = []; // the group's roles (GroupRoles)

  const TERMS = [1, 24, 24 * 7, 24 * 30]; // hours
  const USES = [0, 1, 5, 10, 25, 100];
  const DEBOUNCE_MS = 350; // a burst of log events is one read of the list
  const QUICK = 'quick'; // the note of the quick invitation (the app marks it so)
  const RENEW_BEFORE = 24 * 60 * 60; // the next quick link takes over a day before the end
  const MAX_ACTIVE = 20; // the app refuses the 21st: one number for the panel and the refusal
  let quick = '';
  let list = null; // null: the group takes no managed invitations (an open one, an older core)
  let error = '';
  let copied = '';
  let making = null; // { label, hours, uses, role }
  let busy = false;
  let cleaning = null; // { total, done }: invitations going away in the background
  let dupsDone = 0;
  let doneKey = 'chats.inv.dupsDone'; // what was just revoked: duplicates or all of mine
  let inviting = null; // { q, picked: Set, role, sent, busy }
  let saving = null; // { pass, again }
  let ensuring = false;
  let loadedFor = '';
  let timer = 0;
  let askQuick = false;
  let showHistory = false; // finished invitations are hidden in the list, never revoked for that

  // A change of the members is a hint to read the list again, nothing more: it never asks for an
  // invitation. The debounce keeps a burst of log events down to one read, so an invitation that
  // comes to the log cannot wake the panel into making another one.
  onMount(() => membersVersion.subscribe(() => scheduleRefresh()));

  $: if (conv.groupId !== loadedFor) {
    loadedFor = conv.groupId;
    quick = '';
    list = null;
    error = '';
    copied = '';
    making = null;
    inviting = null;
    saving = null;
    cleaning = null;
    dupsDone = 0;
    showHistory = false;
    scheduleRefresh(true); // the first opening without a quick link asks for one
  }

  function scheduleRefresh(ask = false) {
    askQuick = askQuick || ask;
    clearTimeout(timer);
    timer = setTimeout(() => {
      timer = 0;
      const asking = askQuick;
      askQuick = false;
      void refreshList(asking);
    }, DEBOUNCE_MS);
  }

  async function refreshList(ask = false) {
    error = '';
    const id = conv.groupId;
    try {
      list = (await App.GroupInvites(id)) || [];
    } catch (_) {
      list = null;
    }
    if (id !== conv.groupId) return; // the panel moved to another group while reading
    const found = (list || []).find((i) => i.label === QUICK && i.mine && i.state === 'active' && i.link);
    if (found) {
      quick = found.link;
      // the next one is asked for a day before the end, once: the old one still works today
      if (ask && conv.can.invite && found.exp - Date.now() / 1000 < RENEW_BEFORE) await ensureQuick();
      return;
    }
    quick = ''; // what was shown is gone (or never was there)
    if (!ask || !conv.can.invite) return;
    await ensureQuick();
  }

  // the quick link is asked for on purpose: the first opening without one, or the button
  async function ensureQuick() {
    if (ensuring) return;
    if (atCap) {
      error = capText;
      return;
    }
    ensuring = true;
    try {
      quick = await App.GetGroupInvite(conv.groupId);
      await refreshList();
    } catch (err) {
      quick = '';
      error = errText(err);
    } finally {
      ensuring = false;
    }
  }

  // duplicates picks the own invitations that repeat another one: nothing was used through any of
  // them, and they differ only in the moment they were made. The newest (the list is newest first)
  // of each set stays, the rest go.
  function duplicates(items) {
    const sets = new Map();
    for (const inv of items || []) {
      if (!inv.mine || inv.used > 0 || inv.state !== 'active') continue;
      const k = [inv.label, inv.uses, inv.role, inv.approval ? 1 : 0].join('|');
      const set = sets.get(k);
      if (set) set.push(inv.n);
      else sets.set(k, [inv.n]);
    }
    const out = [];
    for (const set of sets.values()) {
      for (let i = 1; i < set.length; i++) out.push(set[i]);
    }
    return out;
  }
  $: dups = duplicates(list);
  $: activeMine = (list || []).filter((i) => i.mine && i.state === 'active').length;
  $: atCap = activeMine >= MAX_ACTIVE;
  $: capText = $t('chats.inv.full', { n: MAX_ACTIVE });

  // the log takes one event per revocation, so they go one after another in the background: the
  // screen stays alive, and the list is read once when they are gone
  async function revokeMany(ids, renewQuick, done = 'chats.inv.dupsDone') {
    if (!ids.length) return;
    doneKey = done;
    cleaning = { total: ids.length, done: 0 };
    for (const n of ids) {
      try {
        await App.GroupInviteRevoke(conv.groupId, n);
      } catch (_) {
        // an invitation already gone is not a reason to stop the rest
      }
      cleaning = { ...cleaning, done: cleaning.done + 1 };
      await new Promise((r) => setTimeout(r, 0)); // let the screen breathe between two events
    }
    const total = cleaning.total;
    cleaning = null;
    await refreshList();
    if (renewQuick && !quick && conv.can.invite && !atCap) await ensureQuick();
    dupsDone = total;
    setTimeout(() => (dupsDone = 0), 3000);
  }
  async function cleanDuplicates() {
    const ids = duplicates(list);
    if (!ids.length) return;
    if (!(await ask({ message: $t('chats.inv.dupsAsk', { n: ids.length }), confirm: $t('chats.inv.dups', { n: ids.length }), danger: true }))) return;
    await revokeMany(ids, true);
  }

  // "Отозвать все мои": the same one-by-one path (the log has one event per revocation); asking
  // for a new quick link here would undo what the person just asked for, so it is not asked.
  function mineActive(items) {
    return (items || []).filter((i) => i.mine && i.state === 'active').map((i) => i.n);
  }
  async function revokeAllMine() {
    const ids = mineActive(list);
    if (!ids.length) return;
    if (!(await ask({ message: $t('chats.inv.revokeAllAsk', { n: ids.length }), confirm: $t('chats.inv.revokeAll', { n: ids.length }), danger: true }))) return;
    await revokeMany(ids, false, 'chats.inv.revokeAllDone');
  }

  // the finished invitations stay in the list's memory; the panel hides them, it does not touch the log
  function visibleInvites(items, history) {
    return (items || []).filter((i) => history || i.state === 'active');
  }
  function showFinished(on) {
    showHistory = !!on;
  }
  $: doneCount = (list || []).filter((i) => i.state !== 'active').length;
  $: mineCount = mineActive(list).length;
  $: visible = visibleInvites(list, showHistory);
  $: quickApp = fromWebLink(quick);
  $: quickWeb = webLinkOf(quickApp) || (/^https:\/\//i.test(quick) ? quick : '');
  $: givable = roles.filter((r) => r.canEdit && r.rank < 100);
  // SPACE-CREATE-1: the forms used to open on '' (the core's default, the member role), and a member
  // without the right to manage roles gets no role pills at all. So the invitation form opens on the
  // role this space remembered on this device (a template's role, a local preference, not a group
  // setting), and that role is added to the pills when the list does not offer it — an older core, or
  // a role above the caller. The v2 core itself lists every built-in role, subscriber included.
  // Without that right the role pills are hidden, so the button that promises a role is hidden too:
  // the member keeps the plain invitation.
  $: spaceRole = defaultInviteRole(conv.groupId);
  $: roleItems = [
    { value: '', label: $t('chats.inv.defaultRole') },
    ...givable.map((r) => ({ value: r.id, label: roleName(r.id), color: hexColor(r.color) || 'var(--faint)' })),
    ...(spaceRole && !givable.some((r) => r.id === spaceRole) ? [{ value: spaceRole, label: roleName(spaceRole), color: 'var(--faint)' }] : []),
  ];
  $: termItems = TERMS.map((h) => ({ value: h, label: termLabel(h) }));
  $: useItems = USES.map((u) => ({ value: u, label: u ? String(u) : '∞', hint: u ? '' : $t('chats.inv.unlimited') }));

  // contacts invited in their direct chats: each gets an invitation of their own, which their app
  // shows as a card with a button to join
  $: contacts = $chats.filter((c) => c.kind === 'direct' && c.peerId && !c.request && !c.blocked);
  $: shownContacts = inviting ? contacts.filter((c) => !inviting.q.trim() || c.name.toLowerCase().includes(inviting.q.trim().toLowerCase())) : [];
  function togglePick(id) {
    const s = new Set(inviting.picked);
    s.has(id) ? s.delete(id) : s.add(id);
    inviting = { ...inviting, picked: s };
  }
  async function sendInvites() {
    if (atCap) {
      error = capText;
      return;
    }
    inviting = { ...inviting, busy: true };
    error = '';
    try {
      const n = await App.GroupInviteContacts(conv.groupId, [...inviting.picked], inviting.role);
      inviting = { ...inviting, busy: false, sent: n, picked: new Set() };
      await refreshList();
    } catch (err) {
      inviting = { ...inviting, busy: false };
      error = errText(err);
    }
  }

  async function doCopy(what, value) {
    if (await copy(value)) {
      copied = what;
      setTimeout(() => (copied = ''), 1500);
    }
  }
  // the invitation with a role: the quick link cannot carry one (GetGroupInvite sends Role "")
  function startInvite() {
    making = { label: '', hours: 24 * 7, uses: 0, role: defaultInviteRole(conv.groupId), approval: false };
  }
  async function create() {
    if (atCap) {
      error = capText;
      return;
    }
    busy = true;
    try {
      const inv = await App.GroupInviteCreate(conv.groupId, { label: making.label.trim(), hours: +making.hours, uses: +making.uses, role: making.role, approval: !!making.approval });
      making = null;
      await refreshList();
      doCopy(inv.n, webLinkOf(appLinkOf(inv)) || inv.webLink || inv.link);
    } catch (err) {
      error = errText(err);
    } finally {
      busy = false;
    }
  }
  // the group in a file (.fogzip): its invitation and history, for somebody no member can reach now
  let savedTo = '';
  async function saveFile() {
    busy = true;
    error = '';
    try {
      const path = await App.GroupFileSave(conv.groupId, conv.name, saving.pass);
      if (path) { savedTo = path; saving = null; }
    } catch (err) {
      error = errText(err);
    } finally {
      busy = false;
    }
  }

  async function revoke(inv) {
    if (!(await ask({ message: $t('chats.confirm.revokeInvite'), confirm: $t('chats.revoke'), danger: true }))) return;
    try {
      await App.GroupInviteRevoke(conv.groupId, inv.n);
      await refreshList();
    } catch (err) {
      error = errText(err);
    }
  }
  const termLabel = (h) => (h < 24 ? $t('chats.inv.hours', { n: h }) : $t('chats.inv.days', { n: h / 24 }));
  const when = (s) => new Date(s * 1000).toLocaleString(intlLocale(), { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' });
  const labelOf = (inv) => (inv.label === QUICK ? $t('chats.inv.quickLabel') : inv.label || $t('chats.inv.noLabel'));
  const roleName = (id) => {
    const r = roles.find((x) => x.id === id);
    return r?.title || (r && !r.builtin ? id : $t('chats.role.' + id));
  };
  // the https form is what messengers make tappable; the app's own form is the fallback and the
  // second button. The core's WebLink is used when it is there, the page's builder otherwise.
  const appLinkOf = (inv) => fromWebLink(inv.link || '');
  const webLinkOfInvite = (inv) => inv.webLink || webLinkOf(appLinkOf(inv));
</script>

{#if quick || list}
  <div class="block">
    <div class="row inv-head">
      <span class="eyebrow grow">{$t('chats.invite')}</span>
      {#if list && conv.can.invite && !making}
        <button class="ghost small with-icon" disabled={atCap} on:click={startInvite}><Icon name="plus" size={14} /> {$t('chats.inv.new')}</button>
      {/if}
    </div>
    {#if atCap && conv.can.invite && !making}
      <p class="small faint">{capText}</p>
    {/if}
    {#if conv.can.invite && !quick && !making && !atCap}
      <button class="link-btn small" on:click={ensureQuick}>{$t('chats.inv.quickMake')}</button>
    {/if}
    {#if conv.can.invite && !making && contacts.length}
      <button class="invite-contacts with-icon" on:click={() => (inviting = { q: '', picked: new Set(), role: defaultInviteRole(conv.groupId), sent: 0, busy: false })}>
        <Icon name="userPlus" size={16} /> <span class="grow">{$t('chats.invc.button')}</span><Icon name="chevronRight" size={14} />
      </button>
    {/if}
    {#if quick && !making}
      <div class="copybox">
        <span class="mono grow clip">{quickWeb || quickApp || quick}</span>
        {#if quickWeb}<button class="icon" title={$t('chats.inv.copyWeb')} aria-label={$t('chats.inv.copyWeb')} on:click={() => doCopy('quickWeb', quickWeb)}><Icon name={copied === 'quickWeb' ? 'check' : 'copy'} size={16} /></button>{/if}
      </div>
      <div class="row inv-copy">
        {#if quickWeb}
          <button class="link-btn small" on:click={() => doCopy('quickWeb', quickWeb)}>{copied === 'quickWeb' ? $t('chats.inv.copied') : $t('chats.inv.copyWeb')}</button>
          <span class="faint">·</span>
        {/if}
        <button class="link-btn small" on:click={() => doCopy('quickApp', quickApp || quick)}>{copied === 'quickApp' ? $t('chats.inv.copied') : $t('chats.inv.copyApp')}</button>
      </div>
      <p class="small faint">{$t(list ? 'chats.inv.quickHint' : 'chats.inviteHint')}</p>
      {#if list && conv.can.invite && !atCap && givable.length}
        <button class="link-btn small" on:click={startInvite}>{$t('chats.inv.withRole')}</button>
      {/if}
    {/if}

    {#if list && conv.can.invite && dups.length && !making && !cleaning}
      <button class="link-btn small" on:click={cleanDuplicates}>{$t('chats.inv.dups', { n: dups.length })}</button>
    {/if}
    {#if list && doneCount && !making && !cleaning}
      {#if showHistory}
        <button class="link-btn small" on:click={() => showFinished(false)}>{$t('chats.inv.hideDone')}</button>
      {:else}
        <button class="link-btn small" on:click={() => showFinished(true)}>{$t('chats.inv.showHistory', { n: doneCount })}</button>
      {/if}
    {/if}
    {#if list && conv.can.invite && mineCount && !making && !cleaning}
      <button class="link-btn small" on:click={revokeAllMine}>{$t('chats.inv.revokeAll', { n: mineCount })}</button>
    {/if}
    {#if cleaning}
      <p class="small faint">{$t('chats.inv.dupsRunning', { done: cleaning.done, n: cleaning.total })}</p>
    {/if}
    {#if dupsDone}<p class="small ok">{$t(doneKey, { n: dupsDone })}</p>{/if}

    {#if making}
      <form class="inv-make card" on:submit|preventDefault={create}>
        <label class="field-label" for="inv-label">{$t('chats.inv.label')}</label>
        <input id="inv-label" bind:value={making.label} maxlength="64" placeholder={$t('chats.inv.labelHint')} />
        <span class="field-label">{$t('chats.inv.term')}</span>
        <Pills items={termItems} bind:value={making.hours} label={$t('chats.inv.term')} />
        <span class="field-label">{$t('chats.inv.uses')}</span>
        <Pills items={useItems} bind:value={making.uses} label={$t('chats.inv.uses')} />
        {#if givable.length}
          <span class="field-label">{$t('chats.inv.role')}</span>
          <Pills items={roleItems} bind:value={making.role} label={$t('chats.inv.role')} />
        {/if}
        <label class="toggle">
          <input type="checkbox" bind:checked={making.approval} />
          <span class="knob" aria-hidden="true"></span>
          <span class="small">{$t('chats.inv.approval')}</span>
        </label>
        <div class="row inv-actions">
          <span class="grow"></span>
          <button type="button" class="ghost small" on:click={() => (making = null)}>{$t('common.cancel')}</button>
          <button type="submit" class="primary small" disabled={busy}>{$t('chats.inv.create')}</button>
        </div>
      </form>
    {/if}

    {#if list && !making}
      {#if saving}
        <form class="inv-make" on:submit|preventDefault={saveFile}>
          <span class="small faint">{$t('chats.file.hint')}</span>
          <input type="password" bind:value={saving.pass} placeholder={$t('chats.file.pass')} autocomplete="new-password" />
          {#if saving.pass}
            <input type="password" bind:value={saving.again} placeholder={$t('chats.file.again')} autocomplete="new-password" />
          {/if}
          <div class="row inv-actions">
            <span class="grow"></span>
            <button type="button" class="ghost small" on:click={() => (saving = null)}>{$t('common.cancel')}</button>
            <button type="submit" class="primary small" disabled={busy || saving.pass !== saving.again}>{$t('chats.file.save')}</button>
          </div>
        </form>
      {:else}
        {#if offers('inviteFile')}
        <button class="link-btn small" on:click={() => { saving = { pass: '', again: '' }; savedTo = ''; }}>{$t('chats.file.start')}</button>
        {/if}
        {#if savedTo}<p class="small faint">{$t('chats.file.saved', { path: savedTo })}</p>{/if}
      {/if}
    {/if}

    {#if list && visible.length}
      <div class="inv-list">
        {#each visible as inv (inv.n)}
          <div class="inv-row" class:off={inv.state !== 'active'}>
            <div class="grow inv-meta">
              <span class="nm">{labelOf(inv)}</span>
              <span class="small faint">
                {$t('chats.inv.st.' + inv.state)} · {inv.uses ? $t('chats.inv.usedOf', { n: inv.used, of: inv.uses }) : $t('chats.inv.used', { n: inv.used })}
                {#if inv.state === 'active'}{' · '}{$t('chats.inv.until', { when: when(inv.exp) })}{/if}
                {#if inv.role}{' · '}{roleName(inv.role)}{/if}
                {#if inv.approval}{' · '}{$t('chats.inv.withApproval')}{/if}
              </span>
            </div>
            {#if inv.state === 'active' && (inv.webLink || inv.link)}
              {#if webLinkOfInvite(inv)}
                <button class="icon tiny" title={$t('chats.inv.copyWeb')} aria-label={$t('chats.inv.copyWeb')} on:click={() => doCopy(inv.n + 'web', webLinkOfInvite(inv))}><Icon name={copied === inv.n + 'web' ? 'check' : 'copy'} size={14} /></button>
              {/if}
              <button class="icon tiny" title={$t('chats.inv.copyApp')} aria-label={$t('chats.inv.copyApp')} on:click={() => doCopy(inv.n + 'app', appLinkOf(inv))}><Icon name={copied === inv.n + 'app' ? 'check' : 'copy'} size={14} /></button>
            {/if}
            {#if inv.canRevoke && inv.state === 'active'}
              <button class="icon tiny" title={$t('chats.revoke')} aria-label={$t('chats.revoke')} on:click={() => revoke(inv)}><Icon name="close" size={14} /></button>
            {/if}
          </div>
        {/each}
      </div>
    {/if}
    {#if error}<p class="error small">{error}</p>{/if}
  </div>
{/if}

{#if inviting}
  <Modal width={440} label={$t('chats.invc.title')} on:close={() => (inviting = null)}>
    <div class="invc">
      <div class="invc-head">
        <h3 class="grow">{$t('chats.invc.title')}</h3>
        <button class="icon tiny" aria-label={$t('common.close')} on:click={() => (inviting = null)}><Icon name="close" size={15} /></button>
      </div>
      <p class="small muted">{$t('chats.invc.hint', { name: conv.name })}</p>
      <!-- svelte-ignore a11y-autofocus -->
      <input bind:value={inviting.q} placeholder={$t('chats.invc.search')} autofocus />
      <div class="invc-list">
        {#each shownContacts as c (c.peerId)}
          <button class="invc-row" class:on={inviting.picked.has(c.peerId)} on:click={() => togglePick(c.peerId)}>
            <Avatar id={c.peerId} name={c.name} src={c.avatar} size={34} />
            <span class="grow nm">{c.name}</span>
            <span class="tick" aria-hidden="true">{#if inviting.picked.has(c.peerId)}<Icon name="check" size={13} stroke={3} />{/if}</span>
          </button>
        {:else}
          <p class="small faint">{$t('chats.invc.none')}</p>
        {/each}
      </div>
      {#if givable.length}
        <span class="field-label">{$t('chats.inv.role')}</span>
        <Pills items={roleItems} bind:value={inviting.role} label={$t('chats.inv.role')} />
      {/if}
      {#if inviting.sent}<p class="small ok"><Icon name="check" size={14} stroke={2.4} /> {$t('chats.invc.sent', { n: inviting.sent })}</p>{/if}
      {#if error}<p class="error small">{error}</p>{/if}
      <div class="row inv-actions">
        <span class="grow small faint">{$t('chats.invc.terms')}</span>
        <button class="primary" disabled={inviting.busy || !inviting.picked.size} on:click={sendInvites}>
          {#if inviting.busy}<span class="spinner light"></span>{/if}{$t('chats.invc.send', { n: inviting.picked.size })}
        </button>
      </div>
    </div>
  </Modal>
{/if}

<style>
  .inv-head { align-items: center; gap: 6px; }
  .inv-copy { gap: 6px; align-items: center; }
  .link-btn { background: none; border: 0; padding: 2px 0; color: var(--accent); cursor: pointer; text-align: left; }
  .inv-make { display: flex; flex-direction: column; gap: 6px; margin-top: 8px; }
  .inv-make.card { gap: 8px; padding: 14px; border-radius: var(--r-xl); background: var(--surface-2); border: 1px solid var(--border); }
  .field-label { font-size: 11.5px; font-weight: 650; letter-spacing: 0.03em; text-transform: uppercase; color: var(--faint); margin-top: 4px; }
  .toggle { display: flex; align-items: center; gap: 10px; margin-top: 6px; cursor: pointer; }
  .toggle input { position: absolute; opacity: 0; width: 0; height: 0; }
  .toggle .knob { position: relative; flex: none; width: 34px; height: 20px; border-radius: 99px; background: var(--line); transition: background var(--dur, 0.15s); }
  .toggle .knob::after { content: ''; position: absolute; top: 2px; left: 2px; width: 16px; height: 16px; border-radius: 50%; background: #fff; transition: transform var(--dur, 0.15s); box-shadow: 0 1px 3px rgba(0, 0, 0, 0.3); }
  .toggle input:checked + .knob { background: var(--accent); }
  .toggle input:checked + .knob::after { transform: translateX(14px); }
  .toggle input:focus-visible + .knob { outline: 2px solid var(--accent); outline-offset: 2px; }
  .invite-contacts {
    display: flex; align-items: center; gap: 10px; width: 100%; height: 42px; padding: 0 12px; margin-top: 2px;
    border-radius: 12px; background: var(--accent-soft); color: var(--accent); border: 1px solid transparent; font-weight: 600;
  }
  .invite-contacts:hover:not(:disabled) { background: var(--accent-soft); border-color: var(--accent); }
  .invc { display: flex; flex-direction: column; gap: 10px; padding: 20px; }
  .invc-head { display: flex; align-items: center; }
  .invc-head h3 { margin: 0; font-size: 16px; }
  .invc-list { display: flex; flex-direction: column; gap: 2px; max-height: 300px; overflow-y: auto; margin: 0 -6px; }
  .invc-row { display: flex; align-items: center; gap: 10px; padding: 6px; border-radius: 12px; background: transparent; border: none; text-align: left; color: var(--text); }
  .invc-row:hover:not(:disabled) { background: var(--hover); border: none; }
  .invc-row .nm { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 560; }
  .tick { width: 22px; height: 22px; flex: none; border-radius: 50%; display: grid; place-items: center; border: 2px solid var(--line); color: #fff; }
  .invc-row.on .tick { background: var(--accent); border-color: var(--accent); }
  .ok { color: var(--ok); display: flex; align-items: center; gap: 6px; margin: 0; }
  .inv-actions { margin-top: 6px; gap: 6px; align-items: center; }
  .inv-list { display: flex; flex-direction: column; gap: 2px; margin-top: 10px; }
  .inv-row { display: flex; align-items: center; gap: 6px; min-height: 36px; padding: 2px 4px; border-radius: 8px; }
  .inv-row.off { opacity: 0.55; }
  .inv-meta { display: flex; flex-direction: column; min-width: 0; }
  .inv-meta .nm { font-size: 13px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
