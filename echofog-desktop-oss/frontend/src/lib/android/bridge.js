// The bridge of the Android app (docs/design/android-client.md §2). The web view has no Wails
// runtime; this adapter puts the core's bridge where Wails puts window.go and window.runtime, so the
// screens, lib/api.js and the direct imports of the wails bindings work unchanged.
//
// The Android host sends the page one end of a message port, to its own origin only. The messages
// are lines: "<id>\n<method>\n<arguments as a JSON array>", "open\n<url>" and
// "host\n<id>\n<request>" to the host; "ok\n<id>\n<result JSON>", "err\n<id>\n<text>" and
// "event\n<JSON>" from it.

export const ANDROID_HOST = 'app.echofog.invalid'; // the origin of the app's assets in the web view
export const PORT_MESSAGE = 'efbridge-port';
export const NOT_ON_ANDROID_CODE = 'not-on-android';
const NOT_ALLOWED = 'bridge: the method is not allowed';
const CORE_DOWN = 'the core did not start'; // CoreLifecycle.java
const NOTICE_ID = 'android-notice';
const CHANGE = 'conv:change';
const FILE = 'file:transfer';
const LINK_OPEN = 'link:open';
const RESYNC = 'efbridge:resync'; // events were lost: what is shown is read again
const CALL_RESYNC = 'call:resync'; // the same for a call: the roster and the slots as the core holds them now
// a change of more messages than this is not read one by one: the screen reads the chat again
const CHANGE_LIMIT = 50;

/** The bridge over the host's message port. Calls made before the port arrives wait for it. */
export function createPortBridge(win) {
  const pending = new Map();
  const waiting = [];
  let port = null;
  let listener = () => {};
  let last = 0;

  const send = (line) => (port ? port.postMessage(line) : waiting.push(line));
  // sends line(id) and answers with what the host says about that id
  const request = (line) => {
    const id = ++last;
    return new Promise((resolve, reject) => {
      pending.set(id, { resolve, reject });
      send(line(id));
    });
  };

  function receive(text) {
    const cut = text.indexOf('\n');
    if (cut < 0) return;
    const kind = text.slice(0, cut);
    const rest = text.slice(cut + 1);
    if (kind === 'event') {
      listener(rest);
      return;
    }
    const end = rest.indexOf('\n');
    if (end < 0) return;
    const id = Number(rest.slice(0, end));
    const call = pending.get(id);
    if (!call) return;
    pending.delete(id);
    const body = rest.slice(end + 1);
    if (kind === 'ok') call.resolve(body);
    else call.reject(new Error(body));
  }

  win.addEventListener('message', (e) => {
    // The host's message has no source window; a script of the page, or a frame, always has one.
    if (port || e.source || e.data !== PORT_MESSAGE || e.ports?.length !== 1) return;
    port = e.ports[0];
    port.onmessage = (m) => receive(String(m.data));
    for (const line of waiting.splice(0)) port.postMessage(line);
  });

  return {
    call(name, argsJSON) {
      if (String(name).includes('\n')) return Promise.reject(new Error('a method name is one line'));
      return request((id) => `${id}\n${name}\n${argsJSON}`);
    },
    host(what) {
      if (String(what).includes('\n')) return Promise.reject(new Error('a request is one line'));
      return request((id) => `host\n${id}\n${what}`);
    },
    onEvent(fn) { listener = fn; },
    openURL(url) { send(`open\n${url}`); },
  };
}

/**
 * Puts win.go.main.App and win.runtime over win.__efbridge. Does nothing, and answers false, where
 * Wails already runs or there is no bridge.
 */
export function installShim(win, { unavailable, onRefused = () => {}, onCoreDown = () => {} } = {}) {
  const bridge = win.__efbridge;
  if (win.go || !bridge) return false;

  const methods = new Map();
  const invoke = (name) => async (...args) => {
    let result;
    try {
      result = await bridge.call(name, JSON.stringify(args));
    } catch (err) {
      const text = String(err?.message || err);
      if (text.startsWith(CORE_DOWN)) onCoreDown(text.slice(CORE_DOWN.length).replace(/^:?\s*/, ''));
      if (!text.startsWith(NOT_ALLOWED)) throw new Error(text);
      onRefused(name);
      throw Object.assign(new Error(unavailable()), { code: NOT_ON_ANDROID_CODE });
    }
    return result ? JSON.parse(result) : undefined;
  };
  const App = new Proxy({}, {
    get(_, name) {
      if (typeof name !== 'string' || name === 'then') return undefined;
      if (!methods.has(name)) methods.set(name, invoke(name));
      return methods.get(name);
    },
  });
  win.go = { main: { App } };
  if (bridge.host) {
    // the link another app opened the app with (VIEW): the host keeps it for the window, which asks about it
    // in its dialog (Shell: TakeStartLink and "link:open"); the core never sees it
    methods.set('TakeStartLink', async () => JSON.parse(await bridge.host('link.start')));
    // what another app shared (PHONE-SHARE-IN-1): the text and the count of files; the host keeps the files'
    // addresses and gives the window none. The host's copy stays until the window drops it, so a share that came while
    // the app was locked is taken after the unlock.
    methods.set('TakeShare', async () => JSON.parse(await bridge.host('share.start')));
    methods.set('DropShare', async () => JSON.parse(await bridge.host('share.drop')));
  }
  if (bridge.host) {
    // what only the Android app has: staying connected. Switching it on asks in the host's own
    // dialog, so a script of the page cannot give the consent.
    const ask = async (what) => JSON.parse(await bridge.host(what));
    win.__efandroid = {
      connection: () => ask('connection'),
      // the system's page of this app, where a refused camera is allowed
      openSettings: () => ask('app.settings'),
      setConnection: (on) => ask(on ? 'connection.ask' : 'connection.off'),
      // the phone's side of a call: the ring the user accepted, and where the sound goes. There is no request
      // that accepts a call or starts one: the user does that on the host's own buttons.
      call: {
        accepted: () => ask('call.accepted'),
        route: () => ask('call.route'),
        speaker: (on) => ask(on ? 'call.speaker' : 'call.earpiece'),
      },
      // the system's picker of one picture: {data} (base64 of the file), {cancelled} or {error}
      pickAvatar: () => ask('avatar.pick'),
      // the microphone of a voice message: the host opens it on a press of the user and shows its own indicator
      // (`arm`: {ok} or {error: gesture|denied|busy}), is told when the recording is over (`done`), and ends it when
      // the app leaves the front (`onStop`)
      voice: {
        arm: () => ask('voice.arm'),
        done: () => ask('voice.done'),
        onStop: (callback) => win.runtime.EventsOnMultiple('voice:stop', callback, -1),
      },
    };
  }

  const listeners = new Map(); // event name -> set of { callback, left }
  const dispatch = (name, data) => {
    const set = listeners.get(name);
    for (const entry of set ? [...set] : []) {
      if (entry.left > 0 && --entry.left === 0) set.delete(entry);
      try { entry.callback(data); } catch (err) { console.error('event listener', name, err); }
    }
  };
  // The phone's event of a changed chat is a signal without texts (docs/design/android-bridge-contract.md):
  // the data is read by call and given to the screens as the desktop sends it, one change after another.
  async function chatChange({ ref, rev, reload, ids = [] }) {
    if (!listeners.get(CHANGE)?.size) return;
    const App = win.go.main.App;
    const rows = (await App.ChatList()) || [];
    const conversation = rows.find((r) => r.ref.kind === ref.kind && r.ref.id === ref.id);
    if (!conversation) return;
    const again = !!reload || ids.length > CHANGE_LIMIT;
    const read = again ? [] : await Promise.all(ids.map((id) => App.ChatMessage(ref, id).catch(() => null)));
    dispatch(CHANGE, { ref, conversation, messages: read.filter(Boolean), reload: again, rev });
  }
  async function readCallAgain() {
    if (!listeners.get(CALL_RESYNC)?.size) return;
    const App = win.go.main.App;
    const [roster, slots] = await Promise.all([App.GetCallRoster(), App.GetCallSlots()]);
    dispatch(CALL_RESYNC, { roster, slots: slots || [] });
  }

  // The phone's event of a changed transfer names it and nothing else: the transfers are read by call. Signals
  // that come while a read runs share the next one.
  let wanted = new Set();
  let every = false;
  let queued = false;
  let reads = Promise.resolve();
  async function readFiles() {
    const ids = wanted;
    const all = every;
    wanted = new Set();
    every = false;
    queued = false;
    if (!listeners.get(FILE)?.size) return;
    for (const t of (await win.go.main.App.ListFileTransfers('')) || []) if (all || ids.has(t.id)) dispatch(FILE, t);
  }
  function fileNews(id) {
    if (id) wanted.add(id);
    else every = true;
    if (queued) return;
    queued = true;
    reads = reads.then(readFiles).catch((err) => console.error('file transfers', err));
  }
  async function readAgain() {
    dispatch('v2:link', {});
    fileNews();
    if (!listeners.get(CHANGE)?.size) return;
    for (const conversation of (await win.go.main.App.ChatList()) || []) {
      dispatch(CHANGE, { ref: conversation.ref, conversation, messages: [], reload: true, rev: 0 });
    }
  }
  let changes = Promise.resolve();
  const inTurn = (work) => { changes = changes.then(work).catch((err) => console.error('chat change', err)); };
  bridge.onEvent((json) => {
    let ev;
    try { ev = JSON.parse(json); } catch (_) { return; }
    // only an event that carries the desktop's name has listeners among the screens
    if (typeof ev?.event !== 'string') return;
    if (ev.event === RESYNC) {
      // a call is not held up by the reading of the chats
      readCallAgain().catch((err) => console.error('call resync', err));
      inTurn(readAgain);
    }
    else if (ev.event === FILE && ev.data && !ev.data.state) fileNews(ev.data.id);
    else if (ev.event === LINK_OPEN) {
      // a link from another app: only text goes to the dialog; the host's copy is dropped so that it does not open twice
      if (typeof ev.data === 'string' && ev.data) dispatch(LINK_OPEN, ev.data);
      bridge.host?.('link.start')?.catch?.(() => {});
    }
    else if (ev.event !== CHANGE) dispatch(ev.event, ev.data);
    else if (ev.data?.ref) inTurn(() => chatChange(ev.data));
  });

  win.runtime = {
    EventsOnMultiple(name, callback, max) {
      const entry = { callback, left: max > 0 ? max : -1 };
      if (!listeners.has(name)) listeners.set(name, new Set());
      listeners.get(name).add(entry);
      return () => listeners.get(name)?.delete(entry);
    },
    EventsOff(...names) { for (const n of names) listeners.delete(n); },
    EventsOffAll() { listeners.clear(); },
    EventsEmit(name, data) { dispatch(name, data); },
    BrowserOpenURL(url) { bridge.openURL(url); },
    // a phone has no file drop
    OnFileDrop() {},
    OnFileDropOff() {},
  };
  return true;
}

/** One plain line over the screens, for what the app cannot do on Android yet. */
export function showNotice(doc, text) {
  if (doc.getElementById(NOTICE_ID)) return;
  const el = doc.createElement('div');
  el.id = NOTICE_ID;
  el.setAttribute('role', 'alert');
  el.textContent = text;
  Object.assign(el.style, {
    position: 'fixed', left: '12px', right: '12px', bottom: '12px', zIndex: '1000', padding: '12px 16px',
    borderRadius: '10px', background: 'var(--danger-soft, #3a1d1d)', color: 'var(--danger-fg, #ffb4b4)',
    textAlign: 'center', pointerEvents: 'none',
  });
  doc.body.appendChild(el);
}
