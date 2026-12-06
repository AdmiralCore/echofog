<script>
  import { createEventDispatcher, onDestroy } from 'svelte';
  import { openChatId, sendVoice } from '../../stores/chats.js';
  import { t } from '../../i18n/index.js';
  import Icon from '../../components/ui/Icon.svelte';
  import { MIN_MS, clockText, micError, startRecording } from '../../voice.js';
  import { playEvent } from '../../sounds.js';

  /** The microphone of the composer: hold to record, let go to send, slide away to cancel. */
  export let replyTo = '';
  export let threadRoot = '';
  export let disabled = false;

  const SLIDE = 80; // this far from where the press began cancels
  const dispatch = createEventDispatcher();
  let state = 'idle'; // 'idle' | 'starting' | 'rec' | 'sending'
  let recording = null;
  let to = null; // the chat, the answer and the thread the recording began in
  let from = { x: 0, y: 0 };
  let away = false;
  let letGo = false;
  let presses = 0; // a microphone that answers a press already given up is let go of
  let ms = 0;
  let note = '';
  let noteTimer = 0;

  function say(key) {
    note = key;
    clearTimeout(noteTimer);
    noteTimer = setTimeout(() => (note = ''), 6000);
  }

  async function begin() {
    if (state !== 'idle' || disabled) return;
    state = 'starting';
    const press = ++presses;
    letGo = false;
    away = false;
    ms = 0;
    note = '';
    to = { chat: openChatId(), replyTo, thread: threadRoot };
    try {
      const r = await startRecording({ onTick: (v) => (ms = v), onLimit: finish, onAbort: abort });
      // let go while the microphone was being asked for: nothing was said yet
      if (press !== presses || state !== 'starting' || letGo) {
        r.cancel();
        if (press === presses && state === 'starting') { state = 'idle'; say('chats.voice.short'); }
        return;
      }
      recording = r;
      state = 'rec';
      playEvent('voice.rec.start');
    } catch (err) {
      if (press !== presses) return;
      state = 'idle';
      say(micError(err));
    }
  }

  // the host ended the recording (the app left the front): it is dropped, not sent
  function abort() {
    presses++;
    recording = null;
    if (state !== 'sending') state = 'idle';
  }

  function drop() {
    if (recording) playEvent('voice.rec.cancel');
    if (recording) recording.cancel();
    recording = null;
    if (state !== 'sending') state = 'idle';
  }

  async function finish() {
    if (state === 'starting') { letGo = true; return; }
    if (state !== 'rec') return;
    if (away) return drop();
    if (recording.ms() < MIN_MS) {
      drop();
      return say('chats.voice.short');
    }
    const r = recording;
    recording = null;
    state = 'sending';
    playEvent('voice.rec.stop');
    try {
      const clip = await r.stop();
      if (await sendVoice({ ...to, ...clip })) dispatch('sent');
    } catch (_) {
      say('chats.voice.failed');
    }
    state = 'idle';
  }

  function down(e) {
    if (e.button) return;
    e.preventDefault();
    try { e.currentTarget.setPointerCapture(e.pointerId); } catch (_) { /* the press still counts */ }
    from = { x: e.clientX || 0, y: e.clientY || 0 };
    begin();
  }
  function move(e) {
    if (state === 'rec') away = Math.hypot((e.clientX || 0) - from.x, (e.clientY || 0) - from.y) > SLIDE;
  }
  // from the keyboard: Enter or Space starts and sends, Escape cancels
  function key(e) {
    if (e.key === 'Escape' && state !== 'idle') {
      e.preventDefault();
      e.stopPropagation();
      drop();
    } else if ((e.key === 'Enter' || e.key === ' ') && !e.repeat) {
      e.preventDefault();
      if (state === 'idle') begin();
      else finish();
    }
  }

  onDestroy(() => { clearTimeout(noteTimer); drop(); });
</script>

<span class="voice-rec">
  {#if state === 'rec'}
    <span class="rec-line" class:away role="status"><i class="dot" aria-hidden="true"></i><b>{clockText(ms)}</b> <span>{$t(away ? 'chats.voice.release' : 'chats.voice.slide')}</span></span>
  {:else if note}
    <span class="rec-line" role="alert">{$t(note)}</span>
  {/if}
  <button type="button" class="send mic" data-silent class:ready={state === 'rec'} disabled={disabled || state === 'sending'}
    title={$t('chats.voice.record')} aria-label={$t('chats.voice.record')} aria-pressed={state === 'rec'}
    on:pointerdown={down} on:pointermove={move} on:pointerup={finish} on:pointercancel={drop} on:lostpointercapture={drop} on:keydown={key}
    on:contextmenu|preventDefault><Icon name="mic" size={18} /></button>
</span>

<style>
  .voice-rec { position: relative; display: flex; flex: none; }
  .mic { touch-action: none; user-select: none; }
  .rec-line {
    position: absolute; right: 0; bottom: calc(100% + 10px); width: max-content; max-width: min(320px, 80vw);
    display: flex; align-items: center; gap: 8px; padding: 8px 12px; font-size: 13px; z-index: 5;
    background: var(--surface-2); border: 1px solid var(--border); border-radius: var(--r-md); color: var(--text);
  }
  .rec-line.away { color: var(--muted); }
  .dot { width: 8px; height: 8px; border-radius: 50%; background: var(--danger); }
  .away .dot { background: var(--muted); }
</style>
