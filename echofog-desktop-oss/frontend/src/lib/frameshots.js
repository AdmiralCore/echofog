// Frames of the call's streams for the functions over them (STREAM-FREEZE-3): the only place that reads a
// tile's video element. A function asks for a frame by the stream's ID and gets a picture it may draw; it
// never holds the element, the MediaStream or the track, and a frame is read at most once a second.
import { createSnapshots } from './overlayfn.js';

/** A picture of the video as it is now (a canvas), or null while it has no frame yet. */
export function grabFrame(video) {
  if (!video || video.readyState < 2 || !(video.videoWidth > 0) || !(video.videoHeight > 0)) return null;
  const c = document.createElement('canvas');
  c.width = video.videoWidth;
  c.height = video.videoHeight;
  c.getContext('2d').drawImage(video, 0, 0);
  return c;
}

/** The video element of a tile on the screen, by its stream ID (the tile carries data-stream). */
export function videoOfStream(streamId) {
  if (!streamId || typeof document === 'undefined') return null;
  const esc = typeof CSS !== 'undefined' && CSS.escape ? CSS.escape(streamId) : streamId;
  return document.querySelector(`[data-stream="${esc}"] video`);
}

/** The snapshot service the booth takes its pictures from (at most one read a second per stream). */
export const boothSnaps = createSnapshots({ read: (streamId) => grabFrame(videoOfStream(streamId)) });
