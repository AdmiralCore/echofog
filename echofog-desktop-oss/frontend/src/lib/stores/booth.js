import { get } from 'svelte/store';
import { App } from '../api.js';
import { callBus } from '../callevents.js';
import { createBoothFlow, visibleTiles, renderFrame, boothRefusal, noteText } from '../booth.js';
import { callService } from '../services/call.service.js';
import { peerName } from './peers.store.js';
import { chatTarget } from './rewind.js';
import { t } from '../i18n/index.js';
import { boothSnaps } from '../frameshots.js';

// The photo booth of a call (MSG-BOOTH-1, docs/protocol/v2/photobooth.md): the store between the dialog and the node. The
// node asks the room before a picture may be saved; this store never makes a picture before that answer.

// the pictures of the tiles come from the snapshot service, never from the video elements (STREAM-FREEZE-3)
const flow = createBoothFlow({ app: App, render: (tiles, frame) => renderFrame(tiles, frame, { snaps: boothSnaps }), tilesOf: visibleTiles, now: () => Date.now() });

// somebody in the call took a snapshot: the room is told in one line, never a picture
callBus.on('snap', (ev) => {
  const name = get(peerName)(ev.from);
  callService.notify(noteText(ev, name, get(t)));
});

/** Asks the room, makes the picture and has the node save it; the refusal comes back in the screen's words. */
export async function takeBooth(args) {
  const r = await flow.take(args);
  if (r.error !== undefined) return { error: boothRefusal(r.error, get(t)) };
  return r;
}

/** Offers the picture to a chat as an ordinary file. */
export const sendBooth = (target, path) => flow.send(target, path);

/** Copies the picture into the folder of received files; returns where it went. */
export const exportBooth = (path) => flow.export(path);

/** Removes a picture that was not sent. */
export const discardBooth = (path) => flow.discard(path);

/** The chat the picture goes to: the chat of the call; null when there is none. */
export const boothTarget = () => chatTarget();
