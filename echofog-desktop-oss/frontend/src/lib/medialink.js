// Keeps the link between the window and the core's media bridge alive during a call. The link never
// leaves the computer, but a change of the computer's networks (a VPN, a virtual machine starting)
// breaks it, and then nobody is heard either way. It is restarted in place: the call stays.

export const QUICK_RETRY_MS = 2500; // the first tries: a loss should be gone within seconds
export const SLOW_RETRY_MS = 10000;
const QUICK_TRIES = 4;

/**
 * restart() renews the link once; alive() is false once the call is over; wait(ms) resolves after
 * ms. lost() starts the tries (one run at a time), up() ends them.
 */
export function createLinkKeeper({ restart, alive, wait = (ms) => new Promise((r) => setTimeout(r, ms)), log }) {
  let down = false;
  let running = false;
  let run = 0;
  let underWay = Promise.resolve(); // the restart that has not returned yet, of this run or an earlier one

  async function keep(mine) {
    for (let n = 1; down && mine === run && alive(); n++) {
      // one restart at a time on the one connection: each makes an offer the other would undo
      await underWay.catch(() => {});
      if (!down || mine !== run || !alive()) break;
      try {
        underWay = restart();
        await underWay;
        log?.info('call', 'the link to the core was restarted', { try: n });
      } catch (err) {
        log?.warn('call', 'restarting the link to the core failed', { try: n, error: String(err?.message || err) });
      }
      if (!down || mine !== run || !alive()) break;
      await wait(n < QUICK_TRIES ? QUICK_RETRY_MS : SLOW_RETRY_MS);
    }
    if (mine === run) running = false;
  }

  return {
    lost() {
      down = true;
      if (running) return;
      running = true;
      keep(++run);
    },
    up() {
      down = false;
      running = false;
      run++; // a run that still waits ends when it wakes
    },
  };
}
