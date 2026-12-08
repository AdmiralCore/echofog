<script>
  import { onMount, tick } from 'svelte';
  import { App, errText, copy } from '../api.js';
  import { me, profile, logout } from '../stores/session.js';
  import { closeChats } from '../stores/chats.js';
  import { panicClear, endCall } from '../stores/call.store.js';
  import { soundSettings, play } from '../sounds.js';
  import { reactionSoundSettings } from '../stores/soundreact.js';
  import { callService, callState } from '../services/call.service.js';
  import { displayName } from '../contact.js';
  import { ownAvatar, loadAvatar, saveAvatar, pickAvatar, avatarFromHost, publishProfile } from '../ownprofile.js';
  import { theme } from '../stores/theme.js';
  import { backdropSettings } from '../stores/backdrops.js';
  import { voiceSaveTraffic } from '../voicecbr.js';
  import { selfId } from '../stores/peers.store.js';
  import { reducedMotion } from '../components/call/backdrops/loop.js';
  import BackdropPicker from '../components/call/BackdropPicker.svelte';
  import Icon from '../components/ui/Icon.svelte';
  import Avatar from '../components/ui/Avatar.svelte';
  import './skin.css';
  import Button from '../components/ui/Button.svelte';
  import IconButton from '../components/ui/IconButton.svelte';
  import Input from '../components/ui/Input.svelte';
  import Tabs from '../components/ui/Tabs.svelte';
  import { openLook } from '../stores/lookpanel.js';
  import Toggle from '../components/ui/Toggle.svelte';
  import FxToggle from '../components/FxToggle.svelte';
  import AvatarPoses from '../components/call/AvatarPoses.svelte';
  import { feedPref, COMPACT_ABOVE } from '../stores/feed.js';
  import { animationMode } from '../motion.js';
  import { achievementsHidden, loadHiddenSwitch, setHideMine } from '../stores/achievements.js';
  import { wrappedHidden, loadWrappedHidden, setWrappedHidden } from '../stores/wrapped.js';
  import { focus } from '../stores/nav.js';
  import { isV2 } from '../stores/protocol.js';
  import { protocolKnown } from '../stores/protocol.js';
  import BootstrapCard from '../components/BootstrapCard.svelte';
  import CountryCard from '../components/CountryCard.svelte';
  import VolunteerCard from '../components/VolunteerCard.svelte';
  import GuardCard from '../components/GuardCard.svelte';
  import ProxyCard from '../components/ProxyCard.svelte';
  import AnonymityCard from '../components/AnonymityCard.svelte';
  import LanCard from '../components/LanCard.svelte';
  import { names, refreshNames } from '../stores/names.js';
  import NamesCard from '../components/NamesCard.svelte';
  import AdvancedCard from '../components/AdvancedCard.svelte';
  import { openLinkDialog } from '../links.js';
  import { features } from '../features.js';
  import AccessCard from '../components/AccessCard.svelte';
  import PrivacyCard from '../components/PrivacyCard.svelte';
  import RememberCard from '../components/RememberCard.svelte';
  import AccountCopyCard from '../components/AccountCopyCard.svelte';
  import DevicesCard from '../components/DevicesCard.svelte';
  import DeviceGuardCard from '../components/DeviceGuardCard.svelte';
  import PasswordCard from '../components/PasswordCard.svelte';
  import AutostartCard from '../components/AutostartCard.svelte';
  import { offers, onPhone } from '../platform.js';
  import AndroidConnectionCard from '../components/AndroidConnectionCard.svelte';
  import NoticesCard from '../components/NoticesCard.svelte';
  import StorageCard from '../components/StorageCard.svelte';
  import ProtocolCard from '../components/ProtocolCard.svelte';
  import Logs from './Logs.svelte';
  import { t, locale, LANGUAGES } from '../i18n/index.js';

  // the name and the picture the members of the spaces see
  let avatarInput;
  let profileError = '';
  $: loadAvatar($profile);
  $: avatarSrc = $ownAvatar ? 'data:image/jpeg;base64,' + $ownAvatar : '';
  async function saveProfile() {
    profileError = '';
    try { await publishProfile(App, $profile); } catch (err) { profileError = errText(err); }
  }
  async function chooseAvatar(e) {
    const file = e.currentTarget.files?.[0];
    e.currentTarget.value = '';
    if (!file) return;
    try { saveAvatar($profile, await pickAvatar(file)); } catch (err) { profileError = $t(err.message); return; }
    await saveProfile();
  }
  // on the phone the host opens the system's picker and hands over the bytes: the page has no file field
  async function askAvatar() {
    if (!window.__efandroid?.pickAvatar) { avatarInput.click(); return; }
    profileError = '';
    let b64;
    try { b64 = await avatarFromHost(window.__efandroid); } catch (err) { profileError = $t(err.message); return; }
    if (b64 === null) return;
    saveAvatar($profile, b64);
    await saveProfile();
  }
  function dropAvatar() {
    saveAvatar($profile, '');
    saveProfile();
  }

  const THEMES = [
    { id: 'system', label: 'settings.themeSystem', icon: 'monitor' },
    { id: 'light', label: 'settings.themeLight', icon: 'sun' },
    { id: 'dark', label: 'settings.themeDark', icon: 'moon' },
  ];

  // groups of sections on the left; a section belongs to one group. `kw` are the i18n keys whose
  // texts the search looks through (the section's title and hint, plus words people would type).
  const GROUPS = [
    { id: 'profile', label: 'settings.g.profile', icon: 'users' },
    { id: 'look', label: 'settings.g.look', icon: 'palette' },
    { id: 'calls', label: 'settings.g.calls', icon: 'video' },
    { id: 'privacy', label: 'settings.g.privacy', icon: 'shield' },
    { id: 'network', label: 'settings.g.network', icon: 'globe' },
    { id: 'app', label: 'settings.g.app', icon: 'settings' },
    { id: 'diag', label: 'settings.g.diag', icon: 'terminal' },
  ];
  const SECTIONS = [
    { id: 'profile', g: 'profile', kw: ['settings.g.profile', 'settings.displayName', 'settings.yourKey', 'settings.signOut'] },
    { id: 'names', g: 'profile', kw: ['names.title', 'names.hint', 'names.findable'] },
    { id: 'devices', g: 'profile', kw: ['devices.title', 'devices.hint', 'devices.link'] },
    { id: 'accountcopy', g: 'profile', lacks: 'accountCopy', kw: ['accountcopy.title', 'accountcopy.hint', 'accountcopy.save', 'accountcopy.restore'] },
    { id: 'appearance', g: 'look', kw: ['settings.appearance', 'settings.appearanceHint', 'settings.theme', 'settings.themeSystem', 'settings.themeLight', 'settings.themeDark', 'settings.feedTitle', 'settings.motionTitle'] },
    { id: 'language', g: 'look', kw: ['settings.language', 'settings.languageHint'] },
    { id: 'sounds', g: 'look', kw: ['settings.sounds', 'settings.soundsHint', 'settings.volume'] },
    { id: 'voice', g: 'calls', kw: ['settings.voiceTitle', 'settings.voiceSave', 'settings.voiceSaveHint'] },
    { id: 'callbg', g: 'calls', kw: ['settings.callBg', 'settings.callBgHint'] },
    { id: 'avatars', g: 'calls', kw: ['avatarLive.title', 'avatarLive.hint', 'avatarLive.switch', 'avatarLive.overStream'] },
    { id: 'screen', g: 'calls', kw: ['settings.screen', 'settings.screenHint'] },
    { id: 'privacy', g: 'privacy', kw: ['settings.privacy', 'settings.privacyHint', 'settings.blocked', 'chats.receipts.switch'] },
    { id: 'achieve', g: 'privacy', lacks: 'achievements', kw: ['settings.achieveTitle', 'settings.achieveHint', 'ach.title'] },
    { id: 'password', g: 'privacy', kw: ['password.title'] },
    { id: 'remember', g: 'privacy', kw: ['remember.title'] },
    { id: 'devguard', g: 'privacy', kw: ['devguard.title', 'devguard.capture'] },
    { id: 'lock', g: 'privacy', kw: ['settings.lockTitle', 'settings.lockHint'] },
    { id: 'network', g: 'network', kw: ['settings.network', 'settings.networkHint', 'settings.directSocket', 'access.title', 'access.modeLabel', 'access.yourInvite'] },
    { id: 'country', g: 'network', kw: ['country.title', 'country.hint', 'country.auto', 'country.none'] },
    { id: 'volunteer', g: 'network', lacks: 'volunteer', kw: ['volunteer.title', 'volunteer.hint', 'volunteer.alwaysOn'] },
    { id: 'anon', g: 'network', lacks: 'anon', kw: ['anon.title'] },
    { id: 'lan', g: 'network', kw: ['lan.title', 'lan.hint', 'lan.switch'] },
    { id: 'guard', g: 'network', kw: ['guard.title'], v1: true },
    { id: 'proxy', g: 'network', lacks: 'proxy', kw: ['netproxy.title'] },
    { id: 'protocol', g: 'network', lacks: 'protocol', kw: ['protocol.title', 'protocol.hint'] },
    { id: 'boot', g: 'network', kw: ['boot.title'] },
    { id: 'logs', g: 'diag', kw: ['settings.g.diag', 'logs.title', 'logs.subtitle', 'report.open'] },
    { id: 'autostart', g: 'app', kw: ['autostart.title'] },
    { id: 'connection', g: 'app', kw: ['android.connTitle', 'android.connHint'], android: true },
    { id: 'notices', g: 'app', kw: ['android.noticesTitle', 'android.noticesText'], android: true },
    { id: 'links', g: 'app', kw: ['links.title', 'links.hint'] },
    { id: 'advanced', g: 'app', kw: ['advanced.title', 'advanced.hint', 'advanced.experimental', 'advanced.walletFunds'] },
    { id: 'storage', g: 'app', kw: ['storage.title', 'storage.hint', 'storage.cache', 'storage.clear', 'storage.limit', 'storage.auto'] },
  ];

  refreshNames(); // the search must not offer a section a build without names has nothing in

  const onAndroid = typeof window !== 'undefined' && !!window.__efandroid;

  // the offline banner sends people to the node-address card: open its group
  let active = $focus === 'bootstrap' || $focus === 'country' ? 'network' : $focus === 'diagnostics' ? 'diag' : 'profile';
  let query = '';
  $: q = query.trim().toLowerCase();
  $: searching = q.length > 0;
  const there = (id) => { const x = SECTIONS.find((s) => s.id === id); return !x.lacks || offers(x.lacks); };
  $: hits = new Set(SECTIONS.filter((x) => !($isV2 && x.v1) && there(x.id) && !(x.android && !onAndroid) && !(x.id === 'names' && !$names?.available) && x.kw.some((k) => $t(k).toLowerCase().includes(q))).map((x) => x.id));
  $: shown = (id) => there(id) && (searching ? hits.has(id) : SECTIONS.find((x) => x.id === id).g === active);
  $: anyShown = hits.size > 0;
  function pick(id) { query = ''; active = id; }

  let settings = null;
  let saved = false;
  let error = '';
  let copied = false;
  let wipeText = '';
  let remembered = null; // this profile opens without its password: the start-with-Windows card says what that changes

  // the names of those who joined by the invitation
  let contacts = [];

  onMount(async () => {
    App.GetContacts().then((c) => (contacts = c || [])).catch(() => {});
    callService.checkNativeScreen();
    loadHiddenSwitch();
    loadWrappedHidden();
    try { settings = await App.GetSettings(); } catch (err) { error = errText(err); }
    if ($focus === 'country' || $focus === 'devices') {
      await tick();
      document.getElementById('s-' + $focus)?.scrollIntoView({ block: 'center' });
      focus.set('');
    }
  });

  async function save() {
    error = '';
    try {
      await App.SetSettings({ ...settings, socketBufferMb: Number(settings.socketBufferMb) || 0 });
      settings = await App.GetSettings();
      saved = true;
      setTimeout(() => (saved = false), 1500);
    } catch (err) {
      error = errText(err);
    }
  }

  async function signOut() {
    await endCall();
    closeChats();
    await logout();
  }

  async function wipe() {
    error = '';
    try {
      await panicClear();
      await App.TriggerPanicButton();
    } catch (err) {
      error = errText(err);
    }
    closeChats();
    await logout();
  }

  async function copyKey() {
    copied = await copy($me.pubKey);
    setTimeout(() => (copied = false), 1500);
  }
</script>

<div class="page skin st">
  <header class="head">
    <div class="grow">
      <h1>{$t('settings.title')}</h1>
      <p class="muted small">{$t('settings.subtitle')}</p>
    </div>
  </header>
  {#if error}<p class="error small" role="alert">{error}</p>{/if}

  <div class="layout">
    <aside class="side">
      <Input size="sm" icon="search" type="search" aria-label={$t('settings.search')} placeholder={$t('settings.search')} bind:value={query} spellcheck="false" />
      <nav aria-label={$t('settings.groups')}>
        {#each GROUPS as g}
          <button class="g" class:on={!searching && active === g.id} aria-current={!searching && active === g.id ? 'page' : undefined} on:click={() => pick(g.id)}>
            <Icon name={g.icon} size={16} /> <span>{$t(g.label)}</span>
          </button>
        {/each}
      </nav>
    </aside>

    <div class="pane">
      {#if searching && !anyShown}
        <p class="muted none">{$t('settings.noResults')}</p>
      {/if}

      {#if shown('profile')}
        <section class="card stack" id="s-profile">
          <div class="idrow">
            <Avatar id={$profile} name={($displayName || '').trim() || $profile} src={avatarSrc} size={48} />
            <div class="grow">
              <h2>{($displayName || '').trim() || $profile}</h2>
              <p class="small muted">{$t('settings.profileNamed', { name: $profile })}</p>
            </div>
            {#if offers('signOut')}
              <Button icon="logout" on:click={signOut}>{$t('settings.signOut')}</Button>
            {/if}
          </div>
          <Input label={$t('settings.displayName')} bind:value={$displayName} placeholder={$profile} maxlength="64" on:change={saveProfile} />
          <div>
            <input bind:this={avatarInput} type="file" accept="image/png,image/jpeg,image/webp" hidden on:change={chooseAvatar} />
            <Button on:click={askAvatar}>{$t('settings.avatar.pick')}</Button>
            {#if $ownAvatar}<Button on:click={dropAvatar}>{$t('settings.avatar.remove')}</Button>{/if}
            <p class="small faint">{$t('settings.profileSpaces')}</p>
            {#if profileError}<p class="small error" role="alert">{profileError}</p>{/if}
          </div>
          <div>
            <div class="lbl">{$t($protocolKnown && !$isV2 ? 'settings.yourKey' : 'settings.yourKeyV2')}</div>
            <div class="copybox">
              <span class="mono grow">{$me.pubKey}</span>
              <IconButton icon={copied ? 'check' : 'copy'} label={$t('settings.copyKey')} size="sm" on:click={copyKey} />
            </div>
          </div>
        </section>
      {/if}

      {#if shown('appearance')}
        <section class="card stack" id="s-appearance">
          <div class="card-head">
            <span class="ico"><Icon name="palette" size={16} /></span>
            <div class="grow">
              <h2>{$t('settings.appearance')}</h2>
              <p class="small muted">{$t('settings.appearanceHint')}</p>
            </div>
          </div>
          <div class="themes" role="radiogroup" aria-label={$t('settings.theme')}>
            {#each THEMES as th}
              <button class="theme-opt" class:sel={$theme === th.id} role="radio" aria-checked={$theme === th.id} on:click={() => theme.set(th.id)}>
                <span class="preview {th.id}" aria-hidden="true">
                  <span class="pv-side"></span>
                  <span class="pv-main"><span class="pv-b in"></span><span class="pv-b out"></span><span class="pv-b in short"></span></span>
                </span>
                <span class="row opt-label"><Icon name={th.icon} size={14} /> {$t(th.label)}</span>
              </button>
            {/each}
          </div>
          <div class="field-row">
            <div class="grow">
              <h3>{$t('look.settingsTitle')}</h3>
              <p class="small muted">{$t('look.settingsHint')}</p>
            </div>
            <Button variant="secondary" icon="palette" on:click={() => openLook()}>{$t('look.settingsOpen')}</Button>
          </div>
          <div class="field-row"><FxToggle /></div>
          <div class="field-row">
            <div class="grow">
              <h3>{$t('settings.feedTitle')}</h3>
              <p class="small muted">{$t('settings.feedHint', { n: COMPACT_ABOVE })}</p>
            </div>
            <Tabs variant="segment" label={$t('settings.feedTitle')} bind:value={$feedPref}
              items={[{ id: 'auto', label: $t('settings.feedAuto') }, { id: 'bubbles', label: $t('settings.feedBubbles') }, { id: 'cards', label: $t('look.layout.cards') }, { id: 'compact', label: $t('settings.feedCompact') }]} />
          </div>
          <div class="field-row">
            <div class="grow">
              <h3>{$t('settings.motionMode.title')}</h3>
              <p class="small muted">{$t('settings.motionMode.hint')}</p>
            </div>
            <Tabs variant="segment" label={$t('settings.motionMode.title')} bind:value={$animationMode}
              items={[{ id: 'full', label: $t('settings.motionMode.full') }, { id: 'moderate', label: $t('settings.motionMode.moderate') }, { id: 'off', label: $t('settings.motionMode.off') }]} />
          </div>
        </section>
      {/if}

      {#if shown('language')}
        <section class="card stack" id="s-language">
          <div class="card-head">
            <span class="ico"><Icon name="globe" size={16} /></span>
            <div class="grow">
              <h2>{$t('settings.language')}</h2>
              <p class="small muted">{$t('settings.languageHint')}</p>
            </div>
            <Tabs variant="segment" label={$t('settings.language')} value={$locale} on:change={(e) => locale.set(e.detail)}
              items={[{ id: 'system', label: $t('settings.langSystem') }, ...LANGUAGES.map((l) => ({ id: l.id, label: l.label }))]} />
          </div>
        </section>
      {/if}

      {#if shown('sounds')}
        <section class="card stack" id="s-sounds">
          <div class="card-head">
            <span class="ico"><Icon name="bell" size={16} /></span>
            <div class="grow">
              <h2>{$t('settings.sounds')}</h2>
              <p class="small muted">{$t('settings.soundsHint')}</p>
            </div>
            <Toggle label={$t('settings.sounds')} bind:checked={$soundSettings.enabled} />
          </div>
          <div class="row wrap">
            <div class="grow">
              <h2>{$t('soundreact.setting')}</h2>
              <p class="small muted">{$t('soundreact.settingHint')}</p>
            </div>
            <Toggle label={$t('soundreact.setting')} bind:checked={$reactionSoundSettings.reactions} disabled={!$soundSettings.enabled} />
          </div>
          <div class="row wrap">
            <div class="grow">
              <h2>{$t('settings.soundClicks')}</h2>
              <p class="small muted">{$t('settings.soundClicksHint')}</p>
            </div>
            <Toggle label={$t('settings.soundClicks')} bind:checked={$soundSettings.clicks} disabled={!$soundSettings.enabled} />
          </div>
          <div class="row wrap">
            <div class="grow">
              <h2>{$t('settings.soundRing')}</h2>
              <p class="small muted">{$t('settings.soundRingHint')}</p>
            </div>
            <Toggle label={$t('settings.soundRing')} bind:checked={$soundSettings.ringtone} disabled={!$soundSettings.enabled} />
          </div>
          <div class="vol row" class:off={!$soundSettings.enabled}>
            <Icon name="volumeOff" size={16} />
            <input class="grow" type="range" min="0" max="100" step="5" aria-label={$t('settings.volume')} disabled={!$soundSettings.enabled}
              value={Math.round($soundSettings.volume * 100)}
              on:input={(e) => ($soundSettings.volume = e.target.value / 100)}
              on:change={() => play('receive')} />
            <Icon name="volume" size={16} />
            <span class="pct">{Math.round($soundSettings.volume * 100)}%</span>
          </div>
          <div class="row wrap">
            <span class="small muted">{$t('settings.listen')}</span>
            {#each [['receive', 'settings.sndMessage'], ['send', 'settings.sndSent'], ['ring', 'settings.sndRing'], ['join', 'settings.sndJoin'], ['leave', 'settings.sndLeave'], ['error', 'settings.sndError'], ['mention', 'settings.sndMention'], ['reaction', 'settings.sndReaction'], ['fileIn', 'settings.sndFile'], ['ringback', 'settings.sndRingback'], ['busy', 'settings.sndBusy'], ['invite', 'settings.sndInvite']] as [name, title]}
              <Button size="sm" data-silent disabled={!$soundSettings.enabled} on:click={() => play(name)}>{$t(title)}</Button>
            {/each}
          </div>
        </section>
      {/if}

      {#if shown('voice')}
        <section class="card stack" id="s-voice">
          <div class="card-head">
            <span class="ico"><Icon name="mic" size={16} /></span>
            <div class="grow">
              <h2>{$t('settings.voiceTitle')}</h2>
            </div>
          </div>
          <Toggle label={$t('settings.voiceSave')} hint={$t('settings.voiceSaveHint')} bind:checked={$voiceSaveTraffic} />
        </section>
      {/if}

      {#if shown('avatars')}
        <section class="card stack" id="s-avatars">
          <div class="card-head">
            <span class="ico"><Icon name="users" size={16} /></span>
            <div class="grow">
              <h2>{$t('avatarLive.title')}</h2>
              <p class="small muted">{$t('avatarLive.hint')}</p>
            </div>
          </div>
          <AvatarPoses />
        </section>
      {/if}

      {#if shown('callbg')}
        <section class="card stack" id="s-callbg">
          <div class="card-head">
            <span class="ico"><Icon name="image" size={16} /></span>
            <div class="grow">
              <h2>{$t('settings.callBg')}</h2>
              <p class="small muted">{$t('settings.callBgHint')}</p>
            </div>
          </div>
          <BackdropPicker peer={$selfId} />
          {#if $reducedMotion}<p class="small muted">{$t('settings.callBgStill')}</p>{/if}
          <Toggle label={$t('settings.callBgOthers')} bind:checked={$backdropSettings.others} />
        </section>
      {/if}

      {#if shown('screen')}
        <section class="card stack" id="s-screen">
          <div class="card-head">
            <span class="ico"><Icon name="screenUp" size={16} /></span>
            <div class="grow">
              <h2>{$t('settings.screen')}</h2>
              <p class="small muted">{$callState.nativeScreen.available ? $t('settings.screenHint') : $t('call.capture.unavailable', { reason: $callState.nativeScreen.reason || '…' })}</p>
            </div>
          </div>
          <Tabs variant="segment" label={$t('call.capture')} value={$callState.nativeScreen.available ? $callState.screenCapture : 'webview'} on:change={(e) => callService.setScreenCapture(e.detail)}
            items={[{ id: 'native', label: $t('call.capture.native'), disabled: !$callState.nativeScreen.available }, { id: 'webview', label: $t('call.capture.webview') }]} />
          <p class="small muted">{$callState.screenCapture === 'webview' || !$callState.nativeScreen.available ? $t('call.capture.webviewHint') : $t('call.capture.nativeHint')}</p>
          <Toggle label={$t('call.pick.sound')} hint={$t('call.pick.soundHint')} checked={$callState.screenSound}
            disabled={!$callState.nativeScreen.available || $callState.screenCapture !== 'native'}
            on:change={(e) => callService.setScreenSound(e.detail)} />
        </section>
      {/if}

      {#if shown('privacy')}<div id="s-privacy"><PrivacyCard /></div>{/if}
      {#if shown('achieve')}
        <section class="card stack" id="s-achieve">
          <div class="card-head">
            <span class="ico"><Icon name="trophy" size={16} /></span>
            <div class="grow">
              <h2>{$t('ach.title')}</h2>
              <p class="small muted">{$t('settings.achieveHint')}</p>
            </div>
            <Toggle label={$t('settings.achieveTitle')} checked={$achievementsHidden} on:change={(e) => setHideMine(e.detail).catch((err) => (error = errText(err)))} />
          </div>
          <div class="card-head">
            <div class="grow">
              <p class="small muted">{$t('settings.wrappedHint')}</p>
            </div>
            <Toggle label={$t('settings.wrappedTitle')} checked={$wrappedHidden} on:change={(e) => setWrappedHidden(e.detail).catch((err) => (error = errText(err)))} />
          </div>
        </section>
      {/if}
      {#if shown('names')}<div id="s-names"><NamesCard /></div>{/if}
      {#if shown('devices')}<div id="s-devices"><DevicesCard /></div>{/if}
      {#if shown('accountcopy')}<div id="s-accountcopy"><AccountCopyCard /></div>{/if}
      {#if shown('password')}<div id="s-password"><PasswordCard /></div>{/if}
      {#if shown('remember')}<div id="s-remember"><RememberCard on:state={(e) => (remembered = e.detail.enabled)} /></div>{/if}
      {#if shown('autostart')}<div id="s-autostart"><AutostartCard {remembered} /></div>{/if}
      {#if shown('connection')}<div id="s-connection"><AndroidConnectionCard /></div>{/if}
      {#if onAndroid && shown('notices')}<div id="s-notices"><NoticesCard /></div>{/if}

      {#if shown('network') && settings}
        <section class="card stack" id="s-network">
          <div class="card-head">
            <span class="ico"><Icon name="globe" size={16} /></span>
            <div class="grow">
              <h2>{$t('settings.network')}</h2>
              <p class="small muted">{$t('settings.networkHint')}</p>
            </div>
          </div>
          <Toggle label={$t('settings.directSocket')} hint={$t('settings.directSocketHint')} bind:checked={settings.directSocket} />
          <div class="buf"><Input type="number" label={$t('settings.socketBuffer')} min="1" max="256" bind:value={settings.socketBufferMb} /></div>
          <div class="row"><Button variant="primary" on:click={save}>{$t('common.save')}</Button>{#if saved}<span class="small ok" role="status">{$t('settings.savedRestart')}</span>{/if}</div>
        </section>
      {/if}

      <!-- the invitations: here while the VPN is hidden, on its page while it is shown -->
      {#if shown('network') && !$features.vpn}<div id="s-access"><AccessCard {contacts} /></div>{/if}

      {#if shown('links')}
        <section class="card" id="s-links">
          <div class="card-head">
            <span class="ico"><Icon name="link" size={16} /></span>
            <div class="grow">
              <h2>{$t('links.title')}</h2>
              <p class="small muted">{$t(onPhone() ? 'links.hintPhone' : 'links.hint')}</p>
            </div>
            <Button variant="primary" on:click={() => openLinkDialog('')}>{$t('links.open')}</Button>
          </div>
        </section>
      {/if}

      {#if shown('advanced')}<div id="s-advanced"><AdvancedCard /></div>{/if}
      {#if shown('storage')}<StorageCard />{/if}

      {#if shown('logs')}<div id="s-logs"><Logs embedded /></div>{/if}

      {#if shown('anon')}<div id="s-anon"><AnonymityCard /></div>{/if}
      {#if shown('lan')}<div id="s-lan"><LanCard /></div>{/if}
      {#if shown('country')}<div id="s-country"><CountryCard /></div>{/if}
      {#if $isV2 && shown('volunteer')}<div id="s-volunteer"><VolunteerCard /></div>{/if}
      {#if !$isV2 && shown('guard')}<div id="s-guard"><GuardCard /></div>{/if}
      {#if shown('proxy')}<div id="s-proxy"><ProxyCard /></div>{/if}
      {#if shown('protocol')}<div id="s-protocol"><ProtocolCard /></div>{/if}
      {#if shown('boot')}<div id="s-boot"><BootstrapCard /></div>{/if}

      {#if shown('devguard')}<div id="s-devguard"><DeviceGuardCard /></div>{/if}

      {#if shown('lock')}
        <section class="card stack danger-card" id="s-lock">
          <div class="card-head">
            <span class="ico danger"><Icon name="lock" size={16} /></span>
            <div class="grow">
              <h2>{$t('settings.lockTitle')}</h2>
              <p class="small muted">{$t('settings.lockHint')}</p>
            </div>
          </div>
          <div class="row end">
            <div class="confirm"><Input aria-label={$t('settings.lockTitle')} bind:value={wipeText} placeholder="LOCK" autocomplete="off" /></div>
            <Button variant="danger-solid" disabled={wipeText !== 'LOCK'} on:click={wipe}>{$t('settings.lockNow')}</Button>
          </div>
        </section>
      {/if}
    </div>
  </div>
</div>

<style>
  .st { height: 100%; overflow-y: auto; padding: var(--sp-6) var(--sp-6) var(--sp-12); display: block; }
  .head { max-width: 960px; margin: 0 auto var(--sp-4); display: flex; align-items: flex-end; gap: var(--sp-3); }
  .layout { max-width: 960px; margin: 0 auto; display: grid; grid-template-columns: 208px minmax(0, 1fr); gap: var(--sp-6); align-items: start; }
  .side { position: sticky; top: 0; display: flex; flex-direction: column; gap: var(--sp-3); }
  .side nav { display: flex; flex-direction: column; gap: 2px; }
  .g {
    display: flex; align-items: center; gap: var(--sp-2); height: 32px; padding: 0 var(--sp-3); text-align: left;
    border: none; border-radius: var(--r-md); background: transparent; color: var(--muted); font-size: var(--fs-md); font-weight: var(--fw-medium);
  }
  .g:hover:not(:disabled) { background: var(--hover); color: var(--text); border: none; }
  .g.on, .g.on:hover:not(:disabled) { background: var(--accent-soft); color: var(--accent-fg); }
  .pane { display: flex; flex-direction: column; gap: var(--sp-3); min-width: 0; }
  .none { padding: var(--sp-6) 0; }
  @media (max-width: 760px) {
    .layout { grid-template-columns: minmax(0, 1fr); gap: var(--sp-3); }
    .side { position: static; }
    .side nav { flex-direction: row; flex-wrap: wrap; }
  }

  /* a narrow screen (a phone): a setting is a column, the text over the control of the width of the row */
  @media (max-width: 599px) {
    .field-row > .grow { flex: 1 1 100%; }
    .field-row > :global(button) { width: 100%; justify-content: center; }
  }

  .idrow { display: flex; align-items: center; gap: var(--sp-3); flex-wrap: wrap; }
  .lbl { color: var(--muted); font-size: var(--fs-sm); font-weight: var(--fw-medium); margin-bottom: 6px; }
  .copybox { display: flex; align-items: center; gap: var(--sp-1); padding: 4px 4px 4px var(--sp-3); border-radius: var(--r-md); background: var(--surface-2); border: 1px solid var(--border); }
  .buf { max-width: 240px; }
  .confirm { width: 140px; }
  .end { align-items: flex-end; }
  .field-row { display: flex; align-items: center; gap: var(--sp-3); flex-wrap: wrap; padding-top: var(--sp-3); border-top: 1px solid var(--border); }
  .vol { color: var(--faint); }
  .vol.off { opacity: 0.5; }
  .pct { width: 40px; text-align: right; font-size: var(--fs-xs); color: var(--muted); font-variant-numeric: tabular-nums; }
  .danger-card { border-color: var(--danger-soft); }

  .themes { display: grid; grid-template-columns: repeat(auto-fit, minmax(140px, 1fr)); gap: var(--sp-3); }
  .theme-opt {
    display: flex; flex-direction: column; gap: var(--sp-2); padding: var(--sp-2); border-radius: var(--r-lg); text-align: left; height: auto;
    background: var(--surface-2); border: 1px solid var(--border);
  }
  .theme-opt:hover:not(:disabled) { border-color: var(--border-strong); background: var(--surface-2); }
  .theme-opt.sel, .theme-opt.sel:hover:not(:disabled) { border-color: var(--accent); box-shadow: 0 0 0 3px var(--accent-soft); }
  .opt-label { gap: 6px; font-size: var(--fs-sm); color: var(--muted); padding: 0 var(--sp-1); }
  .theme-opt.sel .opt-label { color: var(--accent-fg); }
  .preview { display: flex; height: 64px; border-radius: var(--r-md); overflow: hidden; border: 1px solid var(--border); }
  .preview.dark { --p-side: #1a1e24; --p-main: #13161b; --p-in: #232932; --p-out: #25635a; }
  .preview.light { --p-side: #fbf8f3; --p-main: #f1ece4; --p-in: #ffffff; --p-out: #1a7f6e; }
  .preview.system { --p-side: linear-gradient(135deg, #fbf8f3 50%, #1a1e24 50%); --p-main: linear-gradient(135deg, #f1ece4 50%, #13161b 50%); --p-in: #8d92a0; --p-out: #4fb8a6; }
  .pv-side { width: 26%; background: var(--p-side); border-right: 1px solid rgba(128, 128, 128, 0.15); }
  .pv-main { flex: 1; background: var(--p-main); display: flex; flex-direction: column; justify-content: center; gap: 4px; padding: 8px; }
  .pv-b { height: 9px; border-radius: 5px; width: 60%; background: var(--p-in); }
  .pv-b.out { align-self: flex-end; background: var(--p-out); width: 50%; }
  .pv-b.short { width: 40%; }
</style>
