// Reads one answer once, without asking the core again on every screen: a protocol change applies
// from the next start, so a known answer is kept. A failed read is not an answer and is not kept —
// the next caller asks again instead of leaving the v1-only screens open for the rest of the session.

/** onceAnswer wraps read() into a function that asks at most once and remembers a real answer. */
export function onceAnswer(read) {
  let known = 0;
  let reading = null;
  return function protocolRunning() {
    if (known) return Promise.resolve(known);
    if (!reading) {
      reading = Promise.resolve()
        .then(read)
        .then((st) => {
          known = Number(st?.running) || 0;
          return known;
        })
        .catch(() => 0)
        .finally(() => {
          reading = null;
        });
    }
    return reading;
  };
}
