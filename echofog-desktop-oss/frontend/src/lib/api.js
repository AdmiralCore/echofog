import { tr } from './i18n/index.js';
import { log } from './uilog.js';
import { isNoRightError } from './rights.js';
import { worded } from './coreerr.js';

// The core's "not built" answer (ErrV2NotBuilt). Screens hide what is not there yet; whatever still
// gets through is said in plain words, with a code for the screens that have a line of their own.
const NOT_BUILT = 'v2 ещё не собран';
export const NOT_BUILT_CODE = 'v2-not-built';

// Thin access to the Go side. Every bound method of main.App is reachable as App.Name(...args).
export const App = new Proxy({}, {
  get(_, name) {
    return (...args) => {
      const fn = window.go?.main?.App?.[name];
      if (!fn) return Promise.reject(new Error(`${String(name)} is not available`));
      // every failed call to the core lands in the log, by method; the arguments do not (they
      // can be passwords or messages)
      return Promise.resolve(fn(...args)).catch((err) => {
        if (name === 'LogUI') throw err;
        if (String(err?.message || err).includes(NOT_BUILT)) {
          log.warn('api', 'method not available in this version', { method: String(name) });
          throw Object.assign(new Error(tr('shell.notInVersion')), { code: NOT_BUILT_CODE });
        }
        // "no right" is an answer, not a fault: the window asks only where the person may, and a
        // refusal that still comes goes to the debug log
        if (isNoRightError(err)) log.debug('api', 'the core refused: no right', { method: String(name) });
        else log.warn('api', 'call to the core failed', { method: String(name), err });
        throw worded(err, tr);
      });
    };
  },
});

export function on(event, cb) {
  if (!window.runtime?.EventsOnMultiple) return () => {};
  return window.runtime.EventsOnMultiple(event, cb, -1);
}

export function openURL(url) {
  if (window.runtime?.BrowserOpenURL) window.runtime.BrowserOpenURL(url);
  else window.open(url, '_blank', 'noopener');
}

export function errText(err, fallback = tr('shell.somethingWrong')) {
  const text = (err && (err.message || String(err))) || fallback;
  // the core refuses a profile of a newer build before it touches it (store.ErrSchemaNewer)
  return /schema is newer than this build/.test(text) ? tr('shell.profileNewer') : text;
}

// waitForBridge resolves once the Wails runtime has attached (or after the timeout).
export async function waitForBridge(timeoutMs = 3000) {
  const start = Date.now();
  while (Date.now() - start < timeoutMs) {
    if (window.go?.main?.App) return true;
    await new Promise((r) => setTimeout(r, 50));
  }
  return !!window.go?.main?.App;
}

export async function copy(text) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch (_) {
    return false;
  }
}
