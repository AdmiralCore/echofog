// Reads one answer once, without asking the core again on every screen: a protocol change applies
// from the next start, so a known answer is kept. A failed read is not an answer and is not kept —
// the next caller asks again.

/** onceAnswer wraps read() into a function that asks at most once and remembers the answer. */
export function onceAnswer(read) {
  let reading = null;
  return function protocolRunning() {
    if (!reading) {
      reading = Promise.resolve()
        .then(read)
        .then((st) => Number(st?.running) || 0)
        .catch(() => 0);
    }
    return reading;
  };
}
