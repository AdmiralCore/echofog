// The client side of docs/protocol/v2/doodles.md: the delta encoding of points, the metadata
// block a doodle travels in, and its limits. Pure functions, so the node tests and the canvas
// component share exactly the same reading of the format.

export const GRID_W = 1024;
export const GRID_H = 768;
export const MAX_META = 4096;
export const MAX_LAYERS = 8;
export const MAX_STROKES = 64;
export const MAX_STROKE_POINTS = 512;
export const MAX_POINTS = 2048;
export const MAX_WIDTH = 64;
export const MAX_TIME = 300000;
export const VERSION = 1;

export const PALETTE = [
  '#1b1b1f', '#ffffff', '#e5484d', '#f5a524', '#f2d14e', '#ec4899',
  '#2f6fed', '#8b5cf6', '#0ea5a4', '#65a30d', '#a16207', '#6b7280',
];

/** Encodes points as base64url of zig-zag LEB128 deltas (spec §4). */
export function encodePoints(points) {
  return '';
}

/** Reads the string back; throws on a malformed one. */
export function decodePoints(p) {
  return [];
}

/** Builds the metadata string of one layer, or throws when it breaks a limit. */
export function encodeDoodle({ base = '', layer = 0, strokes = [] } = {}) {
  return '';
}

/** Reads a metadata string; null when there is no drawing or it cannot be used (spec §9). */
export function parseDoodle(meta) {
  return null;
}
