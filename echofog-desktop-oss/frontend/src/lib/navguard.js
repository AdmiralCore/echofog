// SEC-WV-1. A link never takes the window away from the app: a click on a link to another origin opens the system
// browser, a link of any other scheme (javascript:, file:, a custom one) does nothing. Components that open links
// themselves (chat messages, the wallet) call preventDefault first; the guard leaves those clicks alone. A window that
// still ends up elsewhere is sent back by Go (app_navguard.go).

/** What a click on href must do: null (an own link, leave it), { open } (system browser) or { block: true }. */
export function linkAction(href, origin) {
  let u;
  try {
    u = new URL(String(href ?? ''), origin + '/');
  } catch (_) {
    return { block: true };
  }
  if (u.origin === origin) return null;
  if (u.protocol === 'http:' || u.protocol === 'https:') return { open: u.href };
  return { block: true };
}

/** Catches link clicks (and middle clicks) on the whole page; open defaults to the Wails runtime's system browser. */
export function installNavGuard(win = window, open = (u) => win.runtime?.BrowserOpenURL?.(u)) {
  const onClick = (e) => {
    if (e.defaultPrevented) return;
    const a = e.target?.closest?.('a[href]');
    if (!a) return;
    const act = linkAction(a.getAttribute('href'), win.location.origin);
    if (!act) return;
    e.preventDefault();
    if (act.open) open(act.open);
  };
  win.document.addEventListener('click', onClick);
  win.document.addEventListener('auxclick', onClick);
}
