// Runs before every other module of the interface: in the Android app it puts the core's bridge in
// place of the Wails runtime. On the desktop and in a browser it does nothing.
import { ANDROID_HOST, createPortBridge, installShim, showNotice } from './bridge.js';
import { tr } from '../i18n/index.js';
import { installBack } from '../back.js';

if (typeof window !== 'undefined' && !window.go) {
  if (!window.__efbridge && window.location.hostname === ANDROID_HOST) window.__efbridge = createPortBridge(window);
  installBack(window); // the host asks it before the system's Back leaves the app
  installShim(window, {
    unavailable: () => tr('shell.notOnAndroid'),
    // the login screen asks for the profiles first: without them there is nothing to log in to
    onRefused: (name) => {
      if (name === 'GetProfiles') showNotice(document, tr('shell.notOnAndroid'));
    },
    // the screens swallow this error at the start: without a line the window would just look empty
    onCoreDown: (error) => showNotice(document, tr('shell.androidCoreDown', { error })),
  });
}
