// Keeps the link between the window and the core's media bridge alive during a call. The link never
// leaves the computer, but a change of the computer's networks (a VPN, a virtual machine starting)
// breaks it, and then nobody is heard either way. It is restarted in place: the call stays.
//
// STREAM-FREEZE-1: a restart that never returns must not block the next one (the old code waited on it
// for ever, so a link lost once stayed lost), so each try has a time limit. After MAX_AUTO tries in a
// row the keeper stops and reports onFailed: the window shows the failure and a button (retry()).

export const QUICK_RETRY_MS = 2500; // the first tries: a loss should be gone within seconds
export const SLOW_RETRY_MS = 10000;
export const ATTEMPT_MS = 5000; // one restart that has not answered by then is given up
export const MAX_AUTO = 3; // automatic tries in a row; then the person decides (retry)
const QUICK_TRIES = 4;

const TIMED_OUT = Symbol('timed out');

/**
 * restart() renews the link once; alive() is false once the call is over; wait(ms) resolves after ms;
 * timeout(ms) resolves when a try has run its time (injectable for tests); onFailed() is called once when
 * MAX_AUTO tries in a row failed. lost() starts the tries (one run at a time), up() ends them, retry()
 * starts again after a failure.
 */
export function createLinkKeeper({
  restart,
  alive,
  wait = (ms) => new Promise((r) => setTimeout(r, ms)),
  timeout = (ms) => new Promise((r) => setTimeout(r, ms)),
  attemptMs = ATTEMPT_MS,
  maxAuto = MAX_AUTO,
  onFailed,
  log,
}) {
  let down = false;
  let running = false;
  let failed = false;
  let run = 0;
  let underWay = Promise.resolve(); // the restart that has not returned yet, of this run or an earlier one

  async function keep(mine) {
    let failures = 0;
    for (let n = 1; down && mine === run && alive(); n++) {
      // one restart at a time on the one connection: each makes an offer the other would undo
      await underWay.catch(() => {});
      if (!down || mine !== run || !alive()) break;
      let outcome;
      try {
        const act = restart();
        underWay = act.catch(() => {});
        const late = timeout(attemptMs).then(() => TIMED_OUT);
        const got = await Promise.race([act.then(() => 'done'), late]);
        if (got === TIMED_OUT) {
          // the restart has not answered: it is abandoned, so the next try is not held up by it
          underWay = Promise.resolve();
          outcome = 'timeout';
          log?.warn('call', 'the link to the core did not answer in time, restart abandoned', { try: n, ms: attemptMs });
        } else {
          outcome = 'done';
          log?.info('call', 'the link to the core was restarted', { try: n });
        }
      } catch (err) {
        outcome = 'failed';
        log?.warn('call', 'restarting the link to the core failed', { try: n, error: String(err?.message || err) });
      }
      if (!down || mine !== run || !alive()) break;
      // an answer is not a repaired link: only up() clears the count (FREEZE-1b F2), so restarts that answer
      // while no link comes up escalate like the failed ones
      if (++failures >= maxAuto) {
        failed = true;
        running = false;
        log?.error('call', 'the link to the core could not be restored; the person decides', { tries: failures });
        onFailed?.();
        return;
      }
      await wait(n < QUICK_TRIES ? QUICK_RETRY_MS : SLOW_RETRY_MS);
    }
    if (mine === run) running = false;
  }

  function start() {
    running = true;
    keep(++run);
  }

  return {
    lost() {
      down = true;
      if (running || failed) return;
      start();
    },
    up() {
      down = false;
      failed = false;
      running = false;
      run++; // a run that still waits ends when it wakes
    },
    /** Starts the tries again after a failure (the person pressed retry). Returns whether it started any. */
    retry() {
      if (!failed) return false;
      failed = false;
      down = true;
      start();
      return true;
    },
    get failed() {
      return failed;
    },
    /** True while a run of tries is under way (a retry that started none leaves this false). */
    get running() {
      return running;
    },
  };
}
