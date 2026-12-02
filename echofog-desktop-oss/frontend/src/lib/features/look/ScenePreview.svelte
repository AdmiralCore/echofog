<script>
  /**
   * The preview of a 3D scene in the gallery: one small canvas for the whole gallery, redrawn for the scene under the pointer or
   * the focus (or the chosen one). It moves by the shared loop only while the window is shown, no call runs and the motion is
   * "full"; otherwise it stands on a frame.
   */
  import { onDestroy } from 'svelte';
  import { t } from '../../i18n/index.js';
  import { level } from '../../motion.js';
  import { isCallActive } from '../../stores/call.store.js';
  import { animate } from '../../components/call/backdrops/loop.js';
  import { glMake, SH } from '../../shaders.js';
  import { parseRgb } from '../../glscene.js';
  import { shouldPlay } from '../../bgfiles.js';

  export let scene = '';

  let cv;
  let gl = null;
  let stop = null;
  let holder;
  let hidden = typeof document !== 'undefined' && document.hidden;
  let began = null;
  const tick = (t) => { if (began === null) began = t; if (gl && scene) gl.draw(t - began + SH[scene].t0, rgb()); };

  function rgb() {
    try {
      const p = document.createElement('i');
      p.style.color = 'var(--accent)';
      holder.append(p);
      const c = parseRgb(getComputedStyle(p).color);
      p.remove();
      return c;
    } catch (_) {
      return [128, 128, 128];
    }
  }

  function release() {
    if (stop) { stop(); stop = null; }
    if (gl) { gl.kill(); gl = null; }
  }

  $: play = shouldPlay({ hidden, level: $level, inCall: $isCallActive, visible: true });
  $: make(scene, cv);
  $: sync(play, gl);

  function make(id, el) {
    release();
    if (!id || !el) return;
    if (el.dataset.scene !== id) return; // the canvas of the scene before: the new one is on its way
    gl = glMake(el, id);
  }
  function sync(on) {
    if (stop) { stop(); stop = null; }
    if (!gl) return;
    if (on) stop = animate(tick);
    else if (scene) gl.draw(SH[scene].t0, rgb());
  }

  const seen = () => { hidden = document.hidden; };
  if (typeof document !== 'undefined') document.addEventListener('visibilitychange', seen);
  onDestroy(() => {
    release();
    if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', seen);
  });
</script>

<div class="pv" bind:this={holder} role="img" aria-label={$t('look.scene.preview')}>
  {#if scene}{#key scene}<canvas bind:this={cv} data-scene={scene} width="320" height="180"></canvas>{/key}{:else}<p class="small muted">{$t('look.scene.none')}</p>{/if}
</div>

<style>
  .pv { aspect-ratio: 16 / 9; width: 100%; border-radius: var(--r-md); border: 1px solid var(--border); background: var(--surface-2); overflow: hidden; display: grid; place-items: center; }
  canvas { width: 100%; height: 100%; display: block; }
</style>
