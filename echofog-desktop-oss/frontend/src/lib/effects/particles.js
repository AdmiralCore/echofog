// Particles of the themes (LOOK-8): 16 kinds drawn on a 2D canvas, and the table "theme -> systems".
export const PARTICLE_KINDS = [];
export const ZONES = ['rail', 'list', 'chat'];
export const KINDS = {};
export const FX_TABLE = {};

/** The systems of a theme that draw in this zone: [{ kind, n, front, opts }] */
export function systemsFor(skin, zone) {
  return [];
}

/** How many particles of a system this zone holds: n shared by area for 'all', by the listed zones otherwise; 0 = by kind. */
export function countFor(sys, box, win) {
  return 0;
}

/** { kind, front, opts, box, P: [particles] } */
export function buildSystem(sys, box, win) {
  return { kind: sys.kind, front: !!sys.front, opts: sys.opts || {}, box, P: [] };
}

/** One frame of a system on a context; acc is 'r,g,b'. A particle that left is born again at the edge. */
export function stepSystem(ctx, s, acc) {}
