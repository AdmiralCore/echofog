<script context="module">
  let sounding = null; // one clip plays at a time
</script>

<script>
  import { onDestroy } from 'svelte';
  import { voiceClip } from '../../stores/chats.js';
  import { t } from '../../i18n/index.js';
  import Icon from '../../components/ui/Icon.svelte';
  import { clockText, fromBase64, parseVoice } from '../../voice.js';

  /** The bubble of a voice message: its loudness, its length, play and seek. The audio is asked for on play only. */
  export let m;
  export let conv;

  const RETRY_MS = 1000;
  const RETRIES = 120;
  let player = null;
  let url = '';
  let playing = false;
  let loading = false;
  let error = '';
  let failed = false; // the download failed: it can be asked for again
  let pos = 0; // 0..1
  let timer = 0;
  let tries = 0;
  let gone = false;

  $: voice = parseVoice(m);
  $: shownMs = voice ? (pos > 0 ? pos * voice.dur : voice.dur) : 0;

  const self = { stop: () => player && playing && pause() };

  function pause() {
    player.pause();
    playing = false;
  }
  function start() {
    if (sounding && sounding !== self) sounding.stop();
    sounding = self;
    playing = true;
    Promise.resolve(player.play()).catch(() => { playing = false; error = 'chats.voice.noplay'; });
  }

  // asks for the clip; while it is still coming, asks again
  async function load(at) {
    loading = true;
    error = '';
    failed = false;
    const r = await voiceClip(conv, m);
    if (gone) return;
    if (r && r.fetching && ++tries < RETRIES) {
      timer = setTimeout(() => load(at), RETRY_MS);
      return;
    }
    loading = false;
    tries = 0;
    if (r && r.failed) {
      failed = true;
      return;
    }
    if (!r || !r.audio) {
      error = r && r.error ? r.error : 'chats.voice.noplay';
      return;
    }
    url = URL.createObjectURL(new Blob([fromBase64(r.audio)], { type: 'audio/ogg' }));
    player = new Audio(url);
    player.ontimeupdate = () => { pos = Math.min(1, (player.currentTime * 1000) / voice.dur); };
    player.onended = () => { playing = false; pos = 0; };
    if (at > 0) seek(at);
    start();
  }

  function toggle() {
    if (loading) return;
    if (!player) load(0);
    else if (playing) pause();
    else start();
  }

  function seek(at) {
    pos = at;
    player.currentTime = (at * voice.dur) / 1000;
  }

  function pick(e) {
    const box = e.currentTarget.getBoundingClientRect();
    const at = box.width ? Math.max(0, Math.min(1, (e.clientX - box.left) / box.width)) : 0;
    if (player) seek(at);
    else if (!loading) load(at);
  }

  function arrows(e) {
    if (!player || (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight')) return;
    e.preventDefault();
    seek(Math.max(0, Math.min(1, pos + (e.key === 'ArrowLeft' ? -5000 : 5000) / voice.dur)));
  }

  onDestroy(() => {
    gone = true;
    clearTimeout(timer);
    if (player) player.pause();
    if (url) URL.revokeObjectURL(url);
    if (sounding === self) sounding = null;
  });
</script>

{#if voice}
  <div class="voice-note">
    <button type="button" class="vplay" title={$t(playing ? 'chats.voice.pause' : 'chats.voice.play')} aria-label={$t(playing ? 'chats.voice.pause' : 'chats.voice.play')}
      aria-busy={loading} on:click|stopPropagation={toggle} on:dblclick|stopPropagation>
      <Icon name={loading ? 'download' : playing ? 'pause' : 'play'} size={16} />
    </button>
    <div class="wave" role="slider" tabindex="0" aria-label={$t('chats.voice.seek')} aria-valuemin="0" aria-valuemax="100" aria-valuenow={Math.round(pos * 100)}
      on:click|stopPropagation={pick} on:keydown={arrows} on:dblclick|stopPropagation>
      {#each voice.wave as v, i}
        <span class="bar" class:played={i < pos * voice.wave.length} style="height:{Math.round(12 + (v / 255) * 88)}%"></span>
      {/each}
    </div>
    <span class="vtime">{clockText(shownMs)}</span>
  </div>
  {#if failed}
    <p class="small danger-text" role="alert">{$t('chats.voice.loadfail')}
      <button type="button" class="vretry" on:click|stopPropagation={() => load(0)} on:dblclick|stopPropagation>{$t('chats.voice.retry')}</button></p>
  {:else if error}<p class="small danger-text" role="alert">{$t(error)}</p>{/if}
{/if}

<style>
  .voice-note { display: flex; align-items: center; gap: 10px; width: min(300px, 62vw); }
  .vplay { width: 34px; height: 34px; flex: none; padding: 0; display: grid; place-items: center; border-radius: 50%; border: none; background: var(--accent); color: var(--accent-ink); }
  .vplay:hover:not(:disabled) { background: var(--accent-hover); }
  .wave { flex: 1; min-width: 0; height: 28px; display: flex; align-items: center; gap: 1px; cursor: pointer; }
  .bar { flex: 1; min-width: 0; border-radius: 2px; background: currentColor; opacity: .35; }
  .bar.played { opacity: .95; }
  .vretry { margin-left: 8px; padding: 2px 10px; font-size: 12px; }
  .vtime { flex: none; font-size: 12px; font-variant-numeric: tabular-nums; opacity: .8; }
</style>
