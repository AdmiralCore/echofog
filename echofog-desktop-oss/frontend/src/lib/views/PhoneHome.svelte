<script>
  // What the Android app shows once there is an account: the way into the network (the desktop's
  // country and entry node cards, as they are) and a short screen of contacts and messages that
  // stands in until the desktop's chats work on a phone (E19-2). The account and its recovery phrase
  // are made on the host's own screens; the page never sees a phrase.
  import { onMount, onDestroy, tick } from 'svelte';
  import { App, errText, copy } from '../api.js';
  import { createPhone } from '../android/phone.js';
  import CountryCard from '../components/CountryCard.svelte';
  import BootstrapCard from '../components/BootstrapCard.svelte';
  import AndroidConnectionCard from '../components/AndroidConnectionCard.svelte';
  import Button from '../components/ui/Button.svelte';
  import Input from '../components/ui/Input.svelte';
  import { t, lang, locale, LANGUAGES } from '../i18n/index.js';

  let st = {
    self: '', link: '', linkError: '', contacts: [], open: '', messages: [],
    draft: '', sending: false, refreshError: '',
  };
  let log;
  const phone = createPhone(App, async (next) => {
    const more = next.messages.length !== st.messages.length || next.open !== st.open;
    st = next;
    if (more) {
      await tick();
      if (log) log.scrollTop = log.scrollHeight;
    }
  });

  let link = '';
  let busy = false;
  let error = '';
  let copied = false;
  let timer;

  async function run(fn) {
    busy = true;
    error = '';
    try {
      await fn();
    } catch (err) {
      error = errText(err);
    } finally {
      busy = false;
    }
  }

  const add = () => run(async () => {
    await phone.add(link);
    link = '';
  });

  // not through run(): the send has its own state, which opening a chat does not clear
  async function send() {
    error = '';
    try {
      await phone.send();
    } catch (err) {
      error = errText(err);
    }
  }

  async function copyLink() {
    copied = await copy(st.link);
    if (copied) setTimeout(() => (copied = false), 1500);
  }

  const refresh = () => {
    if (!document.hidden) phone.refresh();
  };

  onMount(() => {
    refresh();
    timer = setInterval(refresh, 2500);
  });
  onDestroy(() => clearInterval(timer));

  const short = (node) => node.slice(0, 8);
</script>

<main class="phone">
  <header class="row">
    <h1 class="grow">EchoFog</h1>
    <div class="langs" role="group" aria-label={$t('auth.language')}>
      {#each LANGUAGES as l}
        <button class="lang" class:on={$lang === l.id} aria-pressed={$lang === l.id} title={l.label} on:click={() => locale.set(l.id)}>{l.id.toUpperCase()}</button>
      {/each}
    </div>
  </header>

  <section class="card stack">
    <h2>{$t('android.account')}</h2>
    <p class="small muted">{$t('android.accountId')}</p>
    <p class="mono wrap-any">{st.self}</p>
  </section>

  <CountryCard />
  <BootstrapCard />

  <section class="card stack">
    <h2>{$t('android.contacts')}</h2>
    <p class="small muted">{$t('android.shortScreen')}</p>

    <p class="small muted">{$t('android.myLink')}</p>
    {#if st.link}
      <p class="mono small wrap-any link">{st.link}</p>
      <Button size="sm" on:click={copyLink}>{copied ? $t('common.copied') : $t('common.copy')}</Button>
    {:else}
      <p class="small faint" role="status">{st.linkError || $t('android.linkWait')}</p>
    {/if}

    <form class="stack" on:submit|preventDefault={add}>
      <Input bind:value={link} spellcheck="false" autocomplete="off" label={$t('android.linkField')} placeholder={$t('android.addPlaceholder')} />
      <Button type="submit" variant="primary" disabled={busy || !link.trim()}>{$t('android.addContact')}</Button>
    </form>

    {#each st.contacts as c (c.node)}
      <button class="contact" class:on={st.open === c.node} aria-pressed={st.open === c.node} on:click={() => run(() => phone.openChat(c.node))}>
        <span>{c.alias || short(c.node)}</span>
      </button>
    {:else}
      <p class="small faint">{$t('android.noContacts')}</p>
    {/each}
    {#if st.refreshError}<p class="small error" role="status">{st.refreshError}</p>{/if}
    {#if error}<p class="small error" role="alert">{error}</p>{/if}
  </section>

  {#if st.open}
    <section class="card stack">
      <div class="row">
        <h2 class="grow mono">{short(st.open)}</h2>
        <Button size="sm" variant="ghost" on:click={() => phone.closeChat()}>{$t('common.back')}</Button>
      </div>
      <div class="log" bind:this={log} aria-live="polite">
        {#each st.messages as m (m.id)}
          <p class="msg" class:mine={m.mine}>{m.text}</p>
        {:else}
          <p class="small faint">{$t('android.noMessages')}</p>
        {/each}
      </div>
      <form class="stack" on:submit|preventDefault={send}>
        <Input value={st.draft} on:input={(e) => phone.type(e.currentTarget.value)} autocomplete="off" label={$t('android.message')} />
        {#if error}<p class="small error" role="alert">{error}</p>{/if}
        <Button type="submit" variant="primary" disabled={st.sending || !st.draft.trim()}>{$t('android.send')}</Button>
      </form>
    </section>
  {/if}

  <AndroidConnectionCard />
</main>

<style>
  .phone { height: 100%; overflow-y: auto; overflow-x: hidden; display: flex; flex-direction: column; gap: var(--sp-4); padding: var(--sp-4) var(--sp-3); background: var(--bg); }
  .phone > :global(*) { flex: none; }
  header h1 { font-size: var(--fs-xl); }
  .langs { display: flex; gap: 2px; }
  .lang { height: 28px; padding: 0 10px; font-size: var(--fs-xs); font-weight: var(--fw-semibold); border: none; border-radius: var(--r-sm); background: transparent; color: var(--muted); }
  .lang.on { background: var(--accent-soft); color: var(--accent-fg); }
  .wrap-any { overflow-wrap: anywhere; }
  .link { user-select: all; max-height: 5.5em; overflow-y: auto; }
  .contact { display: flex; width: 100%; padding: 10px 12px; text-align: left; border-radius: var(--r-md); background: var(--surface-2); border: 1px solid var(--border); color: var(--text); }
  .contact.on { border-color: var(--accent); background: var(--accent-soft); }
  .log { display: flex; flex-direction: column; gap: var(--sp-1); max-height: 40vh; overflow-y: auto; }
  .msg { align-self: flex-start; max-width: 85%; padding: 7px 11px; border-radius: var(--r-md); background: var(--surface-2); overflow-wrap: anywhere; white-space: pre-wrap; }
  .msg.mine { align-self: flex-end; background: var(--accent-soft); }
</style>
