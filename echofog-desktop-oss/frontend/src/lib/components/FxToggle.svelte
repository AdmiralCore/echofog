<script>
  /**
   * The switch "Effects of themes" (LOOK-8): layers of zones, living landscapes and particles. A block for the panel
   * Appearance and the settings; the host decides where it stands. Off: only the colours of the theme stay.
   */
  import Toggle from './ui/Toggle.svelte';
  import { t } from '../i18n/index.js';
  import { fxSwitch } from '../stores/fx.js';

  let on = true;
  fxSwitch.subscribe((v) => { on = v; });
</script>

<Toggle checked={on} label={$t('look.fx.title')} hint={$t('look.fx.hint')} on:change={(e) => fxSwitch.set(e.detail)} />
