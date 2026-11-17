<script>
  /**
   * The sounds of a group's reactions: those who manage the group bind a short Ogg Opus file (up to 2 s and 48 KB) to an
   * emoji; everyone else hears it when somebody reacts with that emoji. The core and the receivers check the file again.
   */
  import { onMount } from 'svelte';
  import { App } from '../../api.js';
  import { t } from '../../i18n/index.js';
  import { MAX_SOUNDS, fileProblem, saveRefusal } from '../../soundreact.js';
  import { forgetPack } from '../../stores/soundreact.js';
  import Icon from '../../components/ui/Icon.svelte';

  export let conv;

  let list = [];
  let emoji = '';
  let error = '';
  let busy = false;
  let input;
  const ref = () => ({ kind: 'group', id: conv.ref.id });

  async function load() {
    try {
      list = (await App.ChatSounds(ref())) || [];
    } catch (_) {
      list = [];
    }
  }
  onMount(load);

  const toBase64 = (u8) => {
    let s = '';
    for (let i = 0; i < u8.length; i += 0x8000) s += String.fromCharCode(...u8.subarray(i, i + 0x8000));
    return btoa(s);
  };

  async function chosen(e) {
    const file = e.target.files && e.target.files[0];
    e.target.value = '';
    if (!file) return;
    error = '';
    const key = emoji.trim();
    if (!key) { error = $t('soundreact.emoji'); return; }
    if (!list.some((s) => s.emoji === key) && list.length >= MAX_SOUNDS) { error = $t('soundreact.err.full'); return; }
    busy = true;
    try {
      const u8 = new Uint8Array(await file.arrayBuffer());
      let seconds = NaN;
      try {
        const c = new AudioContext();
        seconds = (await c.decodeAudioData(u8.buffer.slice(0))).duration;
        c.close();
      } catch (_) { /* a file that does not decode */ }
      const problem = fileProblem({ bytes: u8.length, head: u8, seconds }, $t);
      if (problem) { error = problem; busy = false; return; }
      await App.ChatSoundSet(ref(), key, toBase64(u8));
      forgetPack(conv.ref.id);
      emoji = '';
      await load();
    } catch (err) {
      error = saveRefusal(err && (err.message || String(err)), $t);
    }
    busy = false;
  }

  async function remove(s) {
    error = '';
    try {
      await App.ChatSoundSet(ref(), s.emoji, '');
      forgetPack(conv.ref.id);
      await load();
    } catch (err) {
      error = saveRefusal(err && (err.message || String(err)), $t);
    }
  }

  async function preview(s) {
    try {
      const bin = atob(s.audio);
      const u8 = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i++) u8[i] = bin.charCodeAt(i);
      const c = new AudioContext();
      const src = c.createBufferSource();
      src.buffer = await c.decodeAudioData(u8.buffer);
      src.connect(c.destination);
      src.onended = () => c.close();
      src.start();
    } catch (_) { /* nothing to play */ }
  }
</script>

<section class="sp block">
  <h3>{$t('soundreact.pack')}</h3>
  <p class="small faint">{$t('soundreact.packHint')}</p>
  {#if list.length === 0}
    <p class="small muted">{$t('soundreact.packEmpty')}</p>
  {:else}
    <ul class="rows">
      {#each list as s (s.emoji)}
        <li class="row">
          <span class="em">{s.emoji}</span>
          <span class="grow small muted">{$t('soundreact.ms', { n: s.durMs })}</span>
          <button type="button" class="ghost" title={$t('soundreact.play')} aria-label={$t('soundreact.play')} on:click={() => preview(s)}><Icon name="volume" size={16} /></button>
          <button type="button" class="ghost" title={$t('soundreact.remove')} aria-label={$t('soundreact.remove')} on:click={() => remove(s)}><Icon name="trash" size={16} /></button>
        </li>
      {/each}
    </ul>
  {/if}
  <div class="row">
    <input class="grow" placeholder={$t('soundreact.emoji')} bind:value={emoji} maxlength="16" spellcheck="false" />
    <button type="button" disabled={busy} on:click={() => input.click()}>{$t('soundreact.pick')}</button>
    <input bind:this={input} type="file" accept=".ogg,.opus,audio/ogg" hidden on:change={chosen} />
  </div>
  {#if error}<p class="error small" role="alert">{error}</p>{/if}
</section>

<style>
  .sp h3 { margin: 0 0 4px; font-size: var(--fs-md); }
  .rows { list-style: none; margin: 0 0 8px; padding: 0; display: flex; flex-direction: column; gap: 4px; }
  .row { display: flex; align-items: center; gap: 6px; }
  .em { font-size: var(--fs-lg); }
</style>
