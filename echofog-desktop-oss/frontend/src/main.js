import './lib/android/boot.js'; // first: in the Android app it stands in for the Wails runtime
import './app.css';
import './skins.css';
import './lookbg.css';
import './skins-landscapes.css';
import './small-motion.css';
import './lib/stores/skin.js';
import './lib/stores/scene.js';
import './lib/stores/accent.js';
import './lib/stores/theme.js';
import './lib/wrappedVoice.js'; // the device's own time in a group's calls, for the recap
import { installMotion } from './lib/motion.js';
installMotion(); // data-motion on <html>: the stylesheet follows the setting "Animations"
import App from './App.svelte';
import { installGlobalErrorLog } from './lib/uilog.js';
import { installNavGuard } from './lib/navguard.js';
import { installDropGuard } from './lib/filedrop.js';

installGlobalErrorLog();
installNavGuard(); // a link to another origin opens the system browser, never the window
installDropGuard(); // nothing dropped on the window is opened by the web view

function start() {
  return new App({ target: document.getElementById('app') });
}

// `npm run dev` with `?mock` runs the UI against a fake core (see lib/dev/mock.js);
// `?mock&gallery` shows the component gallery instead. Both are dropped from a real build.
if (import.meta.env.DEV && new URLSearchParams(location.search).has('mock')) {
  if (new URLSearchParams(location.search).has('gallery')) {
    import('./lib/dev/gallery.js').then((m) => m.default(document.getElementById('app')));
  } else {
    import('./lib/dev/mock.js').then(start);
  }
} else {
  start();
}
