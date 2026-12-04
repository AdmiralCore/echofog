// A timeout of this account in a group, as the window shows it.

/** The whole seconds left until `until` (unix seconds; 0: none), rounded up. */
export function muteLeft(until, nowMs) {
  return Math.max(0, Math.ceil((until * 1000 - nowMs) / 1000));
}

/** The end of the timeout: the time when it is today, else the day and the time. */
export function muteWhen(until, nowMs, locale) {
  const end = new Date(until * 1000);
  const time = { hour: '2-digit', minute: '2-digit' };
  if (end.toDateString() === new Date(nowMs).toDateString()) return end.toLocaleTimeString(locale, time);
  return end.toLocaleString(locale, { day: '2-digit', month: '2-digit', ...time });
}

/** Seconds as m:ss, or h:mm:ss from one hour up. */
export function muteCountdown(secs) {
  const two = (n) => String(n).padStart(2, '0');
  const h = Math.floor(secs / 3600);
  const m = Math.floor((secs % 3600) / 60);
  return h ? `${h}:${two(m)}:${two(secs % 60)}` : `${m}:${two(secs % 60)}`;
}

const realClock = { now: () => Date.now(), every: (fn) => setInterval(fn, 1000), stop: (h) => clearInterval(h) };

/**
 * Tells onLeft the seconds left of a timeout now and every second, and onEnd once when it runs out. Without a running
 * timeout it only says 0. Returns the stop of the watch.
 */
export function watchTimeout(until, onLeft, onEnd, clock = realClock) {
  const first = muteLeft(until, clock.now());
  onLeft(first);
  if (!first) return () => {};
  let beat = clock.every(() => {
    const left = muteLeft(until, clock.now());
    onLeft(left);
    if (left) return;
    stop();
    onEnd();
  });
  function stop() {
    if (beat !== null) clock.stop(beat);
    beat = null;
  }
  return stop;
}
