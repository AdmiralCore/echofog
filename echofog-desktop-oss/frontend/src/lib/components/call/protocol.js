// The protocol the node runs on, read once: a change applies from the next start.
import { App } from '../../api.js';
import { onceAnswer } from './protocol-once.js';

export const protocolRunning = onceAnswer(() => App.GetProtocol());
