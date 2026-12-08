<script>
  import { onPhone } from '../platform.js';
  import { backLayer } from '../back.js';
  import { entryBanner } from '../entrywait.js';
  import { onMount, onDestroy } from 'svelte';
  import { App, openURL, on } from '../api.js';
  import { openLinkDialog, looksLikeLink } from '../links.js';
  import OpenLink from '../components/OpenLink.svelte';
  import ShareIn from '../components/ShareIn.svelte';
  import { shareIn } from '../stores/sharein.js';
  import { hasShare } from '../sharein.js';
  import ErrorScreen from '../components/ErrorScreen.svelte';
  import { errorScreen, notice, noticeKey } from '../errscreen.js';
  import CrashDialog from '../components/CrashDialog.svelte';
  import CountryAsk from '../components/CountryAsk.svelte';
  import { needCountry, refreshCountry } from '../stores/country.js';
  import { profile } from '../stores/session.js';
  import { publisher } from '../ownprofile.js';
  import { chats, activeId, listedChats, activeChannel, openChat } from '../stores/chats.js';
  import { sendPaths } from '../stores/files.js';
  import { handleFileDrop } from '../filedrop.js';
  import AlbumCompose from '../features/chat/AlbumCompose.svelte';
  import AlbumViewer from '../features/chat/AlbumViewer.svelte';
  import { get } from 'svelte/store';
  import { isCallActive, initCallEvents } from '../stores/call.store.js';
  import { loadPeerDirectory } from '../stores/peers.store.js';
  import { view, focus } from '../stores/nav.js';
  import { isV2, protocolKnown } from '../stores/protocol.js';
  import { v2Blocked } from '../stores/protocol.js';
  import { selfCards, railCardShown } from '../stores/panels.js';
  import { anon, refreshAnon } from '../stores/anon.js';
  import { lan, startLan, lanBanner } from '../stores/lan.js';
  import { reduced } from '../motion.js';
  import { fly, slide } from 'svelte/transition';
  import { netStatus, netState, netText } from '../stores/net.js';
  import { resolvedTheme, toggleTheme } from '../stores/theme.js';
  import { displayName, useDisplayName } from '../contact.js';
  import { useDrafts } from '../stores/drafts.js';
  import { bindSounds } from '../soundsBind.js';
  import { bindReactionSounds } from '../stores/soundreact.js';
  import CallOverlay from '../components/ui/CallOverlay.svelte';
  import Chats from './Chats.svelte';
  import Proxy from './Proxy.svelte';
  import Wallet from './Wallet.svelte';
  import Settings from './Settings.svelte';
  import Menu from '../components/ui/Menu.svelte';
  import Tooltip from '../components/ui/Tooltip.svelte';
  import Icon from '../components/ui/Icon.svelte';
  import Avatar from '../components/ui/Avatar.svelte';
  import SpacesRail from '../features/chat/SpacesRail.svelte';
  import ThemeLayers from '../components/ThemeLayers.svelte';
  import LookHost from '../features/look/LookHost.svelte';
  import { openLook } from '../stores/lookpanel.js';
  import { t } from '../i18n/index.js';
  import { features, railDestinations, bottomItems, hotkeyView, viewAllowed, loadFeatures, refreshFunds } from '../features.js';

  // the rail is "where I go": the personal chats and the spaces on top (SpacesRail), then the places of
  // the app at the foot; settings sit behind the avatar, the logs in Settings > Diagnostics. The VPN and the wallet are
  // in the rail only while their flags are on (features.js; hidden by default, UI-HIDE-1).
  // The bottom bar of a very narrow window has no spaces rail, so it holds the personal chats and the settings as well
  $: DEST = railDestinations($features);
  $: BOTTOM = bottomItems($features);
  // a view whose section is hidden is never drawn: the flag may be turned off while it is open
  $: if (!viewAllowed($view, $features)) view.set('chats');
  const goPersonal = () => {
    const c = $chats.find((x) => x.id === $activeId);
    view.set('chats');
    if (c && c.kind === 'group') activeId.set('');
  };
  const tip = (v) => $t(v.label) + (v.key ? ' · ' + v.key : '');
  function openDiag() { focus.set('diagnostics'); view.set('settings'); }
  function menuPick(e) {
    if (e.detail === 'settings') view.set('settings');
    else if (e.detail === 'diag') openDiag();
    else if (e.detail === 'theme') toggleTheme();
  }
  $: avatarMenu = [
    { id: 'settings', label: $t('shell.settings'), icon: 'settings', hint: onPhone() ? '' : 'Ctrl+,' },
    { id: 'diag', label: $t('shell.diagnostics'), icon: 'terminal' },
    { separator: true },
    { id: 'theme', label: $resolvedTheme === 'dark' ? $t('shell.lightTheme') : $t('shell.darkTheme'), icon: $resolvedTheme === 'dark' ? 'sun' : 'moon' },
  ];

  // a newer release on GitHub: one quiet banner, until the user closes it for that version
  const UPDATE_SEEN = 'echofog.updateDismissed';
  const TELEGRAM = 'https://t.me/EchoFogDev';
  let update = null;
  async function checkUpdate() {
    try {
      const u = await App.CheckForUpdate();
      let seen = '';
      try { seen = localStorage.getItem(UPDATE_SEEN) || ''; } catch (_) { /* private mode */ }
      if (u?.newer && u.latest !== seen) update = u;
    } catch (_) { /* offline or GitHub unreachable: nothing to say */ }
  }
  // protocol 2: the node tells when its signed release manifest says an update exists, and what
  // else is worth saying (no entry node in the country, a wrong clock); the screens of failed actions
  function onNotice(n) {
    if (n?.kind === 'update' && n.update) {
      let seen = '';
      try { seen = localStorage.getItem(UPDATE_SEEN) || ''; } catch (_) { /* private mode */ }
      if (n.update.latest !== seen || n.update.important) update = n.update;
    } else if (n && noticeKey(n.kind)) {
      notice.set({ kind: n.kind, text: n.text });
    } else if (n?.kind === 'disk-ok') {
      notice.update((cur) => (cur?.kind?.startsWith('disk-') ? null : cur)); // there is room again
    }
  }
  function dismissUpdate() {
    try { localStorage.setItem(UPDATE_SEEN, update.latest); } catch (_) { /* private mode */ }
    update = null;
  }

  // the last run crashed: a banner until the user opens the report or closes it
  let crash = null;
  let crashOpen = false;
  async function checkCrash() {
    try { crash = await App.LastCrash(); } catch (_) { /* an older core: nothing to say */ }
  }
  function forgetCrash() {
    crash = null;
    crashOpen = false;
    App.ForgetLastCrash().catch(() => {});
  }

  let net = { peerCount: 0, status: 'OFFLINE' };
  let poll;
  let offLan;
  let width = 1200;

  // the sections sit on a narrow icon rail (the space goes to the channels, the call and the chat);
  // a very narrow window moves it to a bottom tab bar
  $: bottom = width < 640;
  // the rail is narrow (icons) unless the user widened it (names beside the icons); a window under 980 px
  // keeps it narrow whatever was chosen. The choice is remembered under the old key: '0' = wide
  let wideNav = false;
  try { wideNav = localStorage.getItem('echofog.navCollapsed') === '0'; } catch (_) {}
  function toggleWide() {
    wideNav = !wideNav;
    try { localStorage.setItem('echofog.navCollapsed', wideNav ? '0' : '1'); } catch (_) {}
  }
  $: rail = !bottom && !(wideNav && width >= 980);
  $: showSpaces = !bottom;
  $: useDisplayName($profile);
  $: useDrafts($profile, App); // what is half-written belongs to the profile, and its node keeps it
  $: myName = ($displayName || '').trim() || $profile || $t('shell.me');
  $: unread = $listedChats.reduce((n, c) => n + (c.unread || 0), 0);
  $: online = netState(net) === 'connected' && net.peerCount > 0;
  // a column on screen carries its own "you" card (the personal list, a space's channels), so the rail
  // does not repeat it
  $: railCard = railCardShown($selfCards);

  // offline: with entry nodes at hand say "Connecting…" at once; after a while offer to open a link or an invitation, or to add a node by hand
  let entries = null;
  let offlineSince = Date.now();
  let now = Date.now();
  let bannerHidden = false;
  let countryPoll;
  let oldProtocolHidden = false; // the protocol 1 note, closed until the next start
  $: if (online) offlineSince = now;
  let lanHidden = false;
  // no internet but the nearby-contacts feature is on: say what still works instead of the node-address advice
  let outsideSince = Date.now();
  $: if ($lan.state !== 'on' || $lan.outside > 0) outsideSince = now;
  $: showLan = lanBanner($lan, now - outsideSince) && !lanHidden && $view !== 'settings';
  $: entryState = !bannerHidden && !showLan && $view !== 'settings' ? entryBanner(online, now - offlineSince, entries) : '';
  function addNode() {
    focus.set('bootstrap');
    view.set('settings');
  }
  $: statusText = netText(net, $t);

  // the members of the spaces see my name and picture: handed over once the core takes them
  const ownProfile = publisher(App, () => $profile);
  async function refresh() {
    try { net = await App.GetNetworkStatus(); netStatus.set(net); } catch (_) { /* keep last */ }
    // asked when connected too: the connection may stand on a remembered node
    try { entries = await App.GetBootstrapNodes(); } catch (_) { /* node not started */ }
    ownProfile.tick(netState(net) === 'connected' && net?.peerCount > 0);
  }

  let offSounds = () => {};
  let offReactSounds = () => {};
  let offLink = () => {};
  let offShare = () => {};
  let offNotice = () => {};
  let offScreen = () => {};
  let offLinkState = () => {};

  // EchoFog links: Ctrl+L opens the dialog; a link pasted outside a text field, a link clicked in a
  // browser while the app runs, and the link that started the app all open it with the link in it
  const typing = (el) => el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));
  function onKey(e) {
    if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'l') {
      e.preventDefault();
      openLinkDialog('');
      return;
    }
    // the places of the rail
    if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey) {
      const to = hotkeyView(e.key, $features); // a hidden section has no key
      if (to) { e.preventDefault(); if (to === 'chats') goPersonal(); else view.set(to); }
    }
  }
  function onPaste(e) {
    if (typing(document.activeElement)) return;
    const text = e.clipboardData?.getData('text') || '';
    if (!looksLikeLink(text)) return;
    e.preventDefault();
    openLinkDialog(text.trim());
  }

  onMount(() => {
    offLink = on('link:open', (link) => openLinkDialog(link || ''));
    // another app shared something (the phone): the host holds it, the window asks who gets it
    const takeShare = () => !onPhone() ? null : App.TakeShare().then((s) => { if (hasShare(s)) shareIn.set(s); }).catch(() => {});
    offShare = on('share:in', takeShare);
    takeShare();
    offNotice = on('app:notice', onNotice);
    offScreen = on('app:error-screen', (s) => errorScreen.set(s));
    // the connection state changes at once (no entry node, a new dial result); the event carries no
    // detail, so it is the signal to read the status again — the poll below stays as the fallback
    offLinkState = on('v2:link', () => refresh());
    App.TakeStartLink().then((link) => { if (link) openLinkDialog(link); }).catch(() => {});
    checkUpdate();
    checkCrash();
    refreshAnon();
    loadFeatures(App).then(() => { if (!$features.wallet) refreshFunds(App, $profile); }); // money in a hidden wallet keeps a way to it
    offLan = startLan();
    offSounds = bindSounds();
    offReactSounds = bindReactionSounds();
    initCallEvents();
    loadPeerDirectory();
    refresh();
    refreshCountry();
    poll = setInterval(() => { now = Date.now(); refresh(); }, 5000);
    countryPoll = setInterval(refreshCountry, 30000); // the automatic country may become known after a while
  });
  // files dropped from the file manager: on the open chat, a chat row or a space (Wails keeps one listener only)
  onMount(() => {
    window.runtime?.OnFileDrop?.((x, y, paths) => handleFileDrop(x, y, paths, {
      elementAt: (px, py) => document.elementFromPoint(px, py),
      activeId: () => (get(view) === 'chats' ? get(activeId) : ''),
      chats: () => get(chats),
      channel: () => get(activeChannel),
      showChats: () => view.set('chats'),
      openChat,
      send: sendPaths,
    }), true);
  });
  onDestroy(() => window.runtime?.OnFileDropOff?.());

  onDestroy(() => { clearInterval(poll); clearInterval(countryPoll); if (offLan) offLan(); offSounds(); offReactSounds(); offLink(); offShare(); offNotice(); offScreen(); offLinkState(); });

  const sectionBack = backLayer(() => view.set('chats'));
  $: sectionBack.set($view !== 'chats');
  onDestroy(sectionBack.destroy);
</script>

<svelte:window bind:innerWidth={width} on:keydown={onKey} on:paste={onPaste} />
<OpenLink />
<ShareIn />
<AlbumCompose />
<AlbumViewer />
<LookHost />
<ErrorScreen />
{#if crash && crashOpen}<CrashDialog {crash} on:close={forgetCrash} />{/if}
<CountryAsk />

<div class="shell" class:bottom>
  <ThemeLayers zone="all" />
  <nav class:rail class:bottom aria-label={$t('shell.sections')}>
    {#if !bottom}
      <div class="brand">
        <span class="mark" aria-hidden="true"><span></span></span>
        <span class="name">EchoFog</span>
      </div>
    {/if}

    {#if bottom}
      <div class="items">
        {#each BOTTOM as v}
          <button class="item" class:active={$view === v.id} aria-current={$view === v.id ? 'page' : undefined} on:click={() => (v.id === 'chats' ? goPersonal() : view.set(v.id))}>
            <span class="ic">
              <Icon name={v.icon} size={18} />
              {#if v.id === 'chats' && unread}<span class="pip">{unread > 99 ? '99+' : unread}</span>{/if}
              {#if v.id === 'chats' && $isCallActive}<span class="live" title={$t('shell.inCall')}></span>{/if}
            </span>
            <span class="label">{$t(v.label)}</span>
          </button>
        {/each}
      </div>
    {/if}

    {#if showSpaces}
      <div class="spaces-slot"><SpacesRail wide={!rail} /></div>
    {/if}

    {#if !bottom}
      <div class="grow" />
      <div class="foot">
        <div class="dest">
          {#each DEST as v}
            <Tooltip text={rail ? tip(v) : ''} placement="right">
              <button class="item" class:active={$view === v.id} aria-current={$view === v.id ? 'page' : undefined} aria-label={$t(v.label)} on:click={() => view.set(v.id)}>
                <span class="ic"><Icon name={v.icon} size={18} /></span>
                <span class="label">{$t(v.label)}</span>
                {#if !rail}<kbd class="small faint">{v.key}</kbd>{/if}
              </button>
            </Tooltip>
          {/each}
        </div>
        {#if width >= 980}
          <Tooltip text={rail ? $t('shell.expandSidebar') : ''} placement="right">
            <button class="theme widen" aria-label={rail ? $t('shell.expandSidebar') : $t('shell.collapseSidebar')} aria-pressed={!rail} on:click={toggleWide}>
              <Icon name={rail ? 'chevronRight' : 'chevronLeft'} size={17} />
              <span class="label">{$t('shell.collapse')}</span>
            </button>
          </Tooltip>
        {/if}
        <Tooltip text={rail ? $t('look.open') : ''} placement="right">
          <button class="theme" aria-label={$t('look.open')} aria-haspopup="dialog" on:click={() => openLook()}>
            <Icon name="palette" size={17} />
            <span class="label">{$t('look.open')}</span>
          </button>
        </Tooltip>
        <!-- a column on screen carries the "you" card, so the rail does not repeat it -->
        {#if railCard}
          <Menu items={avatarMenu} width={236} label={myName} on:select={menuPick}>
            <button slot="trigger" let:toggle let:open class="me" class:active={$view === 'settings'} aria-haspopup="menu" aria-expanded={open}
              title={`${myName} · ${statusText}${$anon && $anon.running && !$anon.broken ? ' · ' + $t('anon.badge.' + $anon.seenBy) : ''}`} on:click={toggle}>
              <span class="av">
                <Avatar id={$profile} name={myName} size={32} />
                <span class="presence" class:on={online}></span>
              </span>
              <span class="who">
                <span class="nm">{myName}</span>
                <span class="st" class:on={online}>{statusText}</span>
                {#if $anon && $anon.running && !$anon.broken}<span class="anon" title={$t('anon.now.' + $anon.seenBy)}><Icon name="eyeOff" size={12} /> {$t('anon.badge.' + $anon.seenBy)}</span>{/if}
              </span>
            </button>
          </Menu>
        {/if}
      </div>
    {/if}
    <ThemeLayers zone="rail" />
  </nav>

  <main>
    <div class="banners">
    {#if $v2Blocked}
      <div class="banner crash" role="alert" transition:slide={{ duration: 200 }}>
        <span class="off-ic crash-ic"><Icon name="info" size={17} /></span>
        <div class="grow off-text"><span>{$t('protocol.blocked')}</span></div>
        <button class="primary small" on:click={() => view.set('settings')}>{$t('shell.settings')}</button>
      </div>
    {/if}
    {#if $needCountry}
      <div class="banner offline" role="status" transition:slide={{ duration: 200 }}>
        <span class="off-ic"><Icon name="info" size={17} /></span>
        <div class="grow off-text"><span>{$t('country.banner')}</span></div>
        <button class="primary small" on:click={() => { focus.set('country'); view.set('settings'); }}>{$t('country.banner.go')}</button>
      </div>
    {/if}
    {#if $protocolKnown && !$isV2 && !oldProtocolHidden}
      <div class="banner offline" role="status" transition:slide={{ duration: 200 }}>
        <span class="off-ic"><Icon name="info" size={17} /></span>
        <div class="grow off-text"><span>{$t('protocol.oldNote')}</span></div>
        <button class="small" on:click={() => view.set('settings')}>{$t('shell.settings')}</button>
        <button class="icon off-x" title={$t('boot.dismiss')} aria-label={$t('boot.dismiss')} on:click={() => (oldProtocolHidden = true)}><Icon name="close" size={15} /></button>
      </div>
    {/if}
    {#if crash && !crashOpen}
      <div class="banner crash" role="alert" transition:slide={{ duration: 200 }}>
        <span class="off-ic crash-ic"><Icon name="info" size={17} /></span>
        <div class="grow off-text">
          <b>{$t('crash.banner')}</b>
          <span class="mono">{crash.reason}</span>
        </div>
        <button class="primary small" on:click={() => (crashOpen = true)}>{$t('crash.details')}</button>
        <button class="icon off-x" title={$t('boot.dismiss')} aria-label={$t('boot.dismiss')} on:click={forgetCrash}><Icon name="close" size={15} /></button>
      </div>
    {/if}
    {#if update}
      <div class="banner update" role="status" transition:slide={{ duration: 200 }}>
        <span class="off-ic up-ic"><Icon name="download" size={17} /></span>
        <div class="grow off-text">
          <b>{update.important ? $t('update.important') + ' · ' : ''}{$t('update.title', { v: update.latest })}</b>
          <span>{update.manifest ? $t('update.textV2', { current: update.current }) : $t('update.text', { current: update.current })}</span>
        </div>
        <button class="primary small" on:click={() => openURL(update.url)}>{update.manifest ? $t('update.notes') : $t('update.download')}</button>
        {#if !update.manifest}<button class="small tg" on:click={() => openURL(TELEGRAM)}>{$t('update.telegram')}</button>{/if}
        <button class="icon off-x" title={$t('boot.dismiss')} aria-label={$t('boot.dismiss')} on:click={dismissUpdate}><Icon name="close" size={15} /></button>
      </div>
    {/if}
    {#if $notice}
      <div class="banner offline" role="status" transition:fly={{ y: -16, duration: 300 }}>
        <span class="off-ic"><Icon name="info" size={17} /></span>
        <div class="grow off-text"><span>{$t(noticeKey($notice.kind))}</span></div>
        <button class="icon off-x" title={$t('boot.dismiss')} aria-label={$t('boot.dismiss')} on:click={() => notice.set(null)}><Icon name="close" size={15} /></button>
      </div>
    {/if}
    {#if showLan}
      <div class="banner offline lan" role="status" transition:slide={{ duration: $reduced ? 0 : 200 }}>
        <span class="off-ic"><Icon name="signal" size={17} /></span>
        <div class="grow off-text">
          <b>{$t('lan.banner.title')}</b>
          <span>{$t('lan.banner.text')}</span>
        </div>
        <button class="icon off-x" title={$t('boot.dismiss')} aria-label={$t('boot.dismiss')} on:click={() => (lanHidden = true)}><Icon name="close" size={15} /></button>
      </div>
    {/if}
    {#if entries?.viaRemembered && $view !== 'settings'}
      <div class="banner offline" role="status" transition:slide={{ duration: 200 }}>
        <span class="off-ic"><Icon name="globe" size={17} /></span>
        <div class="grow off-text"><span>{$t('boot.viaRemembered')}</span></div>
      </div>
    {/if}
    {#if entryState === 'connecting'}
      <div class="banner offline" role="status" transition:slide={{ duration: 200 }}>
        <span class="off-ic"><span class="spinner"></span></span>
        <div class="grow off-text">
          <b>{$t('boot.connectingTitle')}</b>
          <span>{$t('boot.connectingText')}</span>
        </div>
        <button class="small" on:click={() => openLinkDialog('')}>{$t('boot.offlineOpen')}</button>
      </div>
    {:else if entryState}
      <div class="banner offline" role="status" transition:slide={{ duration: 200 }}>
        <span class="off-ic"><Icon name="globe" size={17} /></span>
        <div class="grow off-text">
          <b>{$t('boot.offlineTitle')}</b>
          <span>{$t(entryState === 'unanswered' ? 'boot.unansweredText' : 'boot.offlineText')}</span>
        </div>
        <button class="primary small" on:click={() => openLinkDialog('')}>{$t('boot.offlineOpen')}</button>
        <button class="small" on:click={addNode}>{$t('boot.offlineAction')}</button>
        <button class="icon off-x" title={$t('boot.dismiss')} aria-label={$t('boot.dismiss')} on:click={() => (bannerHidden = true)}><Icon name="close" size={15} /></button>
      </div>
    {/if}
    </div>
    <div class="content">
    <!-- Chats stays mounted so a running call keeps its video elements -->
    <div class="fill" hidden={$view !== 'chats'}><Chats /></div>
    {#key $view}
      {#if $view !== 'chats'}
        <div class="fill enter">
          {#if $view === 'proxy' && viewAllowed($view, $features)}<Proxy />{/if}
          {#if $view === 'wallet' && viewAllowed($view, $features)}<Wallet />{/if}
          {#if $view === 'settings'}<Settings />{/if}
        </div>
      {/if}
    {/key}
    </div>
  </main>
</div>

<CallOverlay />

<style>
  .shell { display: flex; height: 100%; background: var(--bg); }
  .shell.bottom { flex-direction: column-reverse; }

  nav {
    width: 56px; transition: width var(--dur-slow) var(--ease); flex: none; display: flex; flex-direction: column; gap: 2px;
    padding: 12px 8px 8px; background: var(--surface-1); border-right: 1px solid var(--border);
    overflow: hidden; position: relative; z-index: 2;
  }

  .brand { display: flex; align-items: center; gap: 10px; height: 36px; padding: 0 2px 0 6px; margin-bottom: 10px; white-space: nowrap; }
  .name { flex: 1; font-weight: var(--fw-bold); font-size: var(--fs-md); letter-spacing: -0.01em; transition: opacity var(--dur); }
  nav.rail .name { display: none; }
  .mark {
    width: 24px; height: 24px; border-radius: var(--r-md); flex: none; position: relative; overflow: hidden; background: var(--accent);
  }
  .mark span {
    position: absolute; inset: 5px; border-radius: 50%;
    border: 2px solid var(--accent-ink); border-right-color: transparent; transform: rotate(-30deg);
  }
  .mark::after { content: ''; position: absolute; width: 4px; height: 4px; border-radius: 50%; background: var(--accent-ink); left: 10px; top: 10px; }
  nav.rail .brand { margin-bottom: 18px; padding-left: 7px; }

  .items { position: relative; display: flex; flex-direction: column; gap: 2px; }
  .dest { display: flex; flex-direction: column; gap: 2px; padding-bottom: 6px; margin-bottom: 4px; border-bottom: 1px solid var(--border); }
  .dest :global(.host), .foot :global(.host) { display: block; }
  .dest .item, .foot .theme { width: 100%; }
  .dest .item.active { background: var(--surface-3); }
  .dest .item.active::before { content: ''; position: absolute; left: -8px; top: 8px; bottom: 8px; width: 3px; border-radius: 0 3px 3px 0; background: var(--accent); }
  .me.active { background: var(--surface-3); }
  kbd.small { font-size: var(--fs-2xs); }
  .item {
    position: relative; display: flex; gap: 12px; align-items: center; height: 36px; padding: 0 10px;
    background: transparent; border: none; color: var(--muted); font-weight: var(--fw-medium); font-size: var(--fs-md); text-align: left; border-radius: var(--r-md);
  }
  .item:hover:not(:disabled) { background: var(--hover); color: var(--text); border: none; }
  .item.active, .item.active:hover:not(:disabled) { background: transparent; color: var(--text); }
  .item.active .ic { color: var(--accent-fg); }
  .ic { position: relative; display: grid; place-items: center; flex: none; }
  .label { flex: 1; min-width: 0; white-space: nowrap; overflow: hidden; transition: opacity var(--dur); }
  nav.rail .label { display: none; }
  .pip {
    position: absolute; top: -6px; right: -9px; min-width: 16px; height: 16px; padding: 0 4px; border-radius: var(--r-pill);
    background: var(--accent); color: var(--accent-ink); font-size: 10px; font-weight: var(--fw-bold); display: grid; place-items: center;
    box-shadow: 0 0 0 2px var(--surface-1);
  }
  .live {
    position: absolute; bottom: -2px; right: -3px; width: 8px; height: 8px; border-radius: 50%;
    background: var(--ok); box-shadow: 0 0 0 2px var(--surface-1); animation: live 1.8s infinite;
  }
  @keyframes live { 50% { opacity: 0.4; } }

  nav:not(.rail):not(.bottom) { width: 224px; }
  .spaces-slot { margin-top: 4px; min-height: 0; flex: 0 1 auto; overflow-y: auto; overflow-x: hidden; scrollbar-width: none; }
  .spaces-slot::-webkit-scrollbar { display: none; }
  .foot { display: flex; flex-direction: column; gap: 2px; padding-top: 8px; border-top: 1px solid var(--border); }
  .theme, .me {
    display: flex; align-items: center; gap: 12px; padding: 0 10px; height: 36px; border: none; background: transparent;
    color: var(--muted); font-weight: var(--fw-medium); font-size: var(--fs-md); text-align: left; border-radius: var(--r-md); white-space: nowrap; overflow: hidden;
  }
  .theme:hover:not(:disabled), .me:hover:not(:disabled) { background: var(--hover); color: var(--text); border: none; }
  .me { height: 48px; padding: 0 4px; gap: 10px; min-width: 0; max-width: 100%; box-sizing: border-box; }
  nav.rail .me { padding: 0 3px; }
  .av { position: relative; flex: none; }
  .presence { position: absolute; right: -1px; bottom: -1px; width: 10px; height: 10px; border-radius: 50%; background: var(--faint); border: 2px solid var(--surface-1); }
  .presence.on { background: var(--ok); }
  .who { display: flex; flex-direction: column; min-width: 0; line-height: 1.25; transition: opacity var(--dur); }
  nav.rail .who, nav.rail .theme .label { display: none; }
  .nm { color: var(--text); font-weight: var(--fw-semibold); font-size: var(--fs-sm); overflow: hidden; text-overflow: ellipsis; }
  .st { font-size: var(--fs-xs); color: var(--faint); font-weight: var(--fw-regular); }
  .st.on { color: var(--ok-fg); }

  /* bottom tab bar */
  nav.bottom {
    width: 100%; height: 56px; flex-direction: row; padding: 4px 8px; border-right: none; border-top: 1px solid var(--border);
    background: var(--surface-1);
  }
  nav.bottom .items { flex-direction: row; flex: 1; justify-content: space-around; gap: 2px; }
  nav.bottom .item { flex: 1; flex-direction: column; justify-content: center; gap: 2px; height: 48px; padding: 0; font-size: var(--fs-2xs); }
  nav.bottom .label { flex: none; opacity: 1; }
  nav.bottom .item.active { color: var(--accent-fg); }

  /* strips in the flow above the content: they push the page down instead of covering its header */
  .banners { flex: none; display: flex; flex-direction: column; }
  .banners:empty { display: none; }
  .banner {
    display: flex; flex-wrap: wrap; align-items: center; gap: 12px; padding: 6px 12px;
    background: var(--surface-2); border-bottom: 1px solid color-mix(in srgb, var(--warn) 45%, transparent);
  }
  .banner.crash { border-bottom-color: color-mix(in srgb, var(--danger) 50%, transparent); }
  .crash-ic { background: var(--danger-soft) !important; color: var(--danger-fg) !important; }
  .banner.crash .mono { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .banner.update { border-bottom-color: color-mix(in srgb, var(--accent) 45%, transparent); }
  .up-ic { background: var(--accent-soft) !important; color: var(--accent-fg) !important; }
  .tg { background: var(--surface-3); color: var(--text); border: 1px solid var(--border); }
  .off-ic { width: 28px; height: 28px; border-radius: var(--r-md); flex: none; display: grid; place-items: center; background: var(--warn-soft); color: var(--warn-fg); }
  .off-text { flex: 1 1 220px; min-width: 0; display: flex; flex-direction: column; font-size: var(--fs-xs); color: var(--muted); line-height: var(--lh-xs); }
  .off-text b { color: var(--text); font-size: var(--fs-sm); font-weight: var(--fw-semibold); }
  .off-x { width: var(--ctl-sm); height: var(--ctl-sm); }
  main { flex: 1; min-width: 0; min-height: 0; position: relative; display: flex; flex-direction: column; }
  .content { flex: 1; min-height: 0; position: relative; }
  .fill { position: absolute; inset: 0; }
  .fill[hidden] { display: none; }
  /* only a small move in: an animation that cannot run (a hidden or throttled window) must not leave the screen at opacity 0 */
  .enter { animation: view-in var(--dur-slow) var(--ease); }
  @keyframes view-in { from { transform: translateY(4px); } to { transform: none; } }
  @media (prefers-reduced-motion: reduce) { .enter { animation: none; } }
  .anon { display: inline-flex; align-items: center; gap: 4px; font-size: var(--fs-2xs); color: var(--ok-fg); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
</style>
