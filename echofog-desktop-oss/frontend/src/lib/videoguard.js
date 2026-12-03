// The background video must go on by itself whenever the conditions allow (LOOK-VIDEO-1). One pure function says what to do
// (videoStep), and a small guard carries it out on a real <video> element: it listens to what the element and the web view do
// to it, and a timer asks every half second, so that nothing leaves the video paused for good.

const GAP = 250; // play() is not asked more often than this
const BACKOFF = 500; // first wait after a refused play(); doubles up to MAX_WAIT
const MAX_WAIT = 8000;
const STALL = 3000; // a video that should play and does not move for longer than this is restarted from where it stood
const TICK = 500;

/** The state a new video starts from. */
export function videoStart() {
  return { want: false, lastTime: -1, lastAt: 0, nextTry: 0, tries: 0, lastPlayAt: -1e9 };
}

/**
 * What to do with the video now. s is the state, e is what is seen: { now (ms), want (the conditions allow it), paused, ended,
 * currentTime, event? ('played' | 'rejected' | 'ended' | any other: just a nudge) }.
 * Returns { s, act } with act one of 'none' | 'pause' | 'play' | 'rewind-play' | 'restart'.
 */
export function videoStep(s, e) {
  const n = { ...s };
  if (e.event === 'rejected') {
    n.nextTry = e.now + Math.min(BACKOFF * 2 ** n.tries, MAX_WAIT);
    n.tries++;
    return { s: n, act: 'none' };
  }
  if (e.event === 'played') {
    n.tries = 0;
    n.nextTry = 0;
  }
  if (!e.want) {
    n.want = false;
    return { s: n, act: e.paused ? 'none' : 'pause' };
  }
  if (!n.want) { // the conditions have just come back: the clock of the stall starts now
    n.want = true;
    n.lastTime = e.currentTime;
    n.lastAt = e.now;
  }
  if (e.ended || e.event === 'ended') {
    n.lastPlayAt = e.now;
    n.lastAt = e.now;
    n.lastTime = 0;
    return { s: n, act: 'rewind-play' };
  }
  if (e.paused) {
    if (e.now >= n.nextTry && e.now - n.lastPlayAt >= GAP) {
      n.lastPlayAt = e.now;
      n.lastAt = e.now;
      n.lastTime = e.currentTime;
      return { s: n, act: 'play' };
    }
    return { s: n, act: 'none' };
  }
  if (e.currentTime !== n.lastTime) {
    n.lastTime = e.currentTime;
    n.lastAt = e.now;
    return { s: n, act: 'none' };
  }
  if (e.now - n.lastAt > STALL) {
    n.lastAt = e.now;
    return { s: n, act: 'restart' };
  }
  return { s: n, act: 'none' };
}

const EVENTS = ['ended', 'pause', 'stalled', 'waiting', 'suspend', 'loadeddata', 'canplay', 'loadedmetadata', 'error', 'playing'];
const realClock = {
  now: () => Date.now(),
  setInterval: (f, ms) => globalThis.setInterval(f, ms),
  clearInterval: (id) => globalThis.clearInterval(id),
};

/** Looks after one video element. setWant(true|false) says whether the conditions allow it to move. */
export function createVideoGuard(video, clock = realClock) {
  let s = videoStart();
  let want = false;
  let dead = false;
  let pending = null; // the place to go back to after a restart has loaded the file again

  function tryPlay() {
    let p;
    try { p = video.play(); } catch (_) { step('rejected'); return; }
    if (p && typeof p.then === 'function') p.then(() => step('played'), () => step('rejected'));
  }

  function step(event) {
    if (dead) return;
    const r = videoStep(s, { now: clock.now(), want, paused: video.paused, ended: video.ended, currentTime: video.currentTime, event });
    s = r.s;
    if (r.act === 'pause') video.pause();
    else if (r.act === 'play') tryPlay();
    else if (r.act === 'rewind-play') {
      try { video.currentTime = 0; } catch (_) { /* not seekable yet */ }
      tryPlay();
    } else if (r.act === 'restart') {
      pending = video.currentTime;
      video.load();
    }
  }

  function onEvent(ev) {
    if (dead) return;
    if (ev.type === 'loadedmetadata' && pending !== null) {
      try { video.currentTime = pending; } catch (_) { /* the place is gone: it starts from the beginning */ }
      pending = null;
    }
    step(ev.type === 'ended' ? 'ended' : ev.type === 'playing' ? 'played' : ev.type);
  }

  for (const n of EVENTS) video.addEventListener(n, onEvent);
  const timer = clock.setInterval(() => step(null), TICK);

  return {
    video,
    setWant(w) {
      if (w && !want) s = { ...s, lastPlayAt: -1e9, nextTry: 0 }; // the conditions are back: go on at once
      want = !!w;
      step(null);
    },
    /** the element was given another address: it stands paused after loading, and must be played again at once */
    sourceChanged() { pending = null; s = { ...s, lastAt: clock.now(), lastTime: -1, lastPlayAt: -1e9, nextTry: 0 }; },
    destroy() {
      dead = true;
      for (const n of EVENTS) video.removeEventListener(n, onEvent);
      clock.clearInterval(timer);
    },
  };
}
