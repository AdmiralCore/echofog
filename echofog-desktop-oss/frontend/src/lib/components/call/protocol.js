// The protocol the node runs on, read once: a change applies from the next start.
import { App } from '../../api.js';

let reading = null;

export function protocolRunning() {
  if (!reading) {
    reading = App.GetProtocol()
      .then((st) => Number(st?.running) || 0)
      .catch(() => 0);
  }
  return reading;
}
