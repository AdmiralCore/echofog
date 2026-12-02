// Particles of the themes (LOOK-8): 16 kinds drawn on a 2D canvas, and the table "theme -> systems".
// The kinds are the ones of the approved sample (D13). Pure: a kind gets a context, a particle, a box { x, y, w, h } of
// its zone and the accent as 'r,g,b'. No frame loop here: the layers component runs these on the shared loop
// (components/call/backdrops/loop.js).
const R = Math.random;
const TAU = 6.2832;
const CAP = 300;
const dot = (c, x, y, r) => { c.beginPath(); c.arc(x, y, r, 0, TAU); c.fill(); };
const out = (p, z) => p.x < z.x - 4 || p.x > z.x + z.w + 4 || p.y < z.y - 4 || p.y > z.y + z.h + 4;
const GL = '01ABCDEF0123456789ЖЩЯФЭЮ#$%&<>/*+=';
const gl = () => GL[R() * GL.length | 0];

export const KINDS = {
  ember: { mk: (z, f) => ({ x: z.x + R() * z.w, y: f ? z.y + z.h + 10 : z.y + R() * z.h, vx: (R() - .5) * .3, vy: -(.35 + R() * .9), s: .8 + R() * 1.8, l: f ? .6 + R() * .4 : R(), w: R() * 6 }),
    dr(c, p, z) { p.w += .04; p.x += p.vx + Math.sin(p.w) * .25; p.y += p.vy; p.l -= .0035; const a = Math.max(0, p.l); c.fillStyle = `rgba(255,${90 + (a * 110 | 0)},${a * 40 | 0},${a * .85})`; c.shadowColor = 'rgba(255,90,0,.9)'; c.shadowBlur = 6; dot(c, p.x, p.y, p.s); return p.l <= 0 || p.y < z.y - 10; } },
  spark: { mk: (z) => ({ x: z.x + R() * z.w, y: z.y + R() * z.h * .8, vy: .05 + R() * .12, s: .8 + R() * 1.6, w: R() * 6 }),
    dr(c, p, z) { p.w += .04; p.y += p.vy; const a = .25 + .75 * Math.abs(Math.sin(p.w * .6)); c.fillStyle = `rgba(232,176,40,${a * .75})`; c.shadowColor = 'rgba(255,210,90,.9)'; c.shadowBlur = 8; dot(c, p.x, p.y, p.s); return p.y > z.y + z.h; } },
  dust: { mk: (z) => ({ x: z.x + R() * z.w, y: z.y + R() * z.h, vx: (R() - .5) * .12, vy: (R() - .5) * .08, s: .6 + R() * 1.4 }),
    dr(c, p, z) { p.x += p.vx; p.y += p.vy; c.shadowBlur = 0; c.fillStyle = 'rgba(96,62,20,.28)'; dot(c, p.x, p.y, p.s); return out(p, z); } },
  star: { n: (z, o) => Math.min(280, z.w * z.h * (o.top || 1) / 6500 | 0),
    mk: (z, f, i, o) => ({ x: z.x + R() * z.w, y: z.y + R() * z.h * (o.top || 1), s: R() < .12 ? 1.4 + R() * .8 : .4 + R() * .9, w: R() * TAU, v: .008 + R() * .03, h: ['255,255,255', '190,210,255', '255,214,240'][R() * 3 | 0] }),
    dr(c, p, z, o) { p.w += p.v; let a = .3 + .7 * Math.abs(Math.sin(p.w)); if (o.top) a *= 1 - (p.y - z.y) / (z.h * o.top); c.fillStyle = `rgba(${p.h},${a})`; if (p.s > 1.3) { c.shadowColor = `rgba(${p.h},.9)`; c.shadowBlur = 6; } else c.shadowBlur = 0; dot(c, p.x, p.y, p.s); return false; } },
  comet: { mk: () => ({ t: 90 + R() * 360, on: 0 }),
    dr(c, p, z) {
      if (!p.on) { if (--p.t > 0) return false; p.on = 1; p.x = z.x + R() * z.w * .7; p.y = z.y + R() * z.h * .35; p.vx = 7 + R() * 5; p.vy = 2.5 + R() * 2.5; p.l = 1; }
      p.x += p.vx; p.y += p.vy; p.l -= .022; const tx = p.x - p.vx * 12; const ty = p.y - p.vy * 12; const g = c.createLinearGradient(p.x, p.y, tx, ty); g.addColorStop(0, `rgba(255,255,255,${Math.max(0, p.l)})`); g.addColorStop(1, 'rgba(160,180,255,0)');
      c.shadowBlur = 0; c.strokeStyle = g; c.lineWidth = 1.6; c.beginPath(); c.moveTo(p.x, p.y); c.lineTo(tx, ty); c.stroke(); return p.l <= 0;
    } },
  bubble: { mk: (z, f) => ({ x: z.x + R() * z.w, y: f ? z.y + z.h + 12 : z.y + R() * z.h, vy: -(.3 + R() * .9), s: 1.5 + R() * 5, w: R() * TAU }),
    dr(c, p, z) { p.w += .03; p.x += Math.sin(p.w) * .35; p.y += p.vy; c.shadowBlur = 0; c.lineWidth = 1; c.strokeStyle = 'rgba(180,240,255,.38)'; c.beginPath(); c.arc(p.x, p.y, p.s, 0, TAU); c.stroke(); c.fillStyle = 'rgba(220,250,255,.35)'; dot(c, p.x - p.s * .35, p.y - p.s * .35, p.s * .18); return p.y < z.y - 12; } },
  petal: { mk: (z, f) => ({ x: z.x + R() * z.w * 1.15, y: f ? z.y - 12 : z.y + R() * z.h, vy: .35 + R() * .8, vx: -(.15 + R() * .45), s: 3 + R() * 3.5, r: R() * TAU, vr: (R() - .5) * .06, w: R() * TAU, a: .45 + R() * .4, k: R() < .5 ? '246,150,185' : '255,196,214' }),
    dr(c, p, z) { p.w += .02; p.r += p.vr; p.x += p.vx + Math.sin(p.w) * .4; p.y += p.vy; c.shadowBlur = 0; c.fillStyle = `rgba(${p.k},${p.a})`; c.beginPath(); c.ellipse(p.x, p.y, p.s, p.s * (.35 + .25 * Math.abs(Math.sin(p.w * 2))), p.r, 0, TAU); c.fill(); return p.y > z.y + z.h + 12 || p.x < z.x - 12; } },
  snow: { mk: (z, f, i, o) => { const vx = o.vx || 0; const side = f && vx && R() < .5; return { x: side ? z.x + z.w + 5 : z.x + R() * z.w * (vx ? 1.3 : 1), y: side ? z.y + R() * z.h : f ? z.y - 6 : z.y + R() * z.h, vx, vy: (o.vy || .2) * (1 + R() * 3), s: (o.s || .6) * (1 + R() * 2.6), w: R() * TAU, a: .3 + R() * .5 }; },
    dr(c, p, z) { p.w += .015; p.x += p.vx + Math.sin(p.w) * .3; p.y += p.vy; c.shadowBlur = 0; c.fillStyle = `rgba(255,255,255,${p.a})`; dot(c, p.x, p.y, p.s); return p.y > z.y + z.h + 6 || p.x < z.x - 8; } },
  firefly: { mk: (z) => ({ x: z.x + R() * z.w, y: z.y + z.h * (.25 + R() * .75), d: R() * TAU, s: 1.2 + R() * 1.2, w: R() * TAU, v: .015 + R() * .03 }),
    dr(c, p, z) { p.w += p.v; p.d += (R() - .5) * .25; p.x += Math.cos(p.d) * .4; p.y += Math.sin(p.d) * .28; const a = Math.max(0, Math.sin(p.w)) ** 2; c.fillStyle = `rgba(222,255,130,${a * .9})`; c.shadowColor = 'rgba(200,255,90,.95)'; c.shadowBlur = 12; dot(c, p.x, p.y, p.s); return out(p, z); } },
  pollen: { mk: (z) => ({ x: z.x + R() * z.w, y: z.y + R() * z.h, vx: .12 + R() * .3, vy: -(.03 + R() * .15), s: .8 + R() * 1.3, w: R() * TAU }),
    dr(c, p, z) { p.w += .02; p.x += p.vx; p.y += p.vy + Math.sin(p.w) * .15; c.fillStyle = `rgba(255,255,240,${.45 + .4 * Math.sin(p.w * 1.3) ** 2})`; c.shadowColor = 'rgba(255,250,200,.9)'; c.shadowBlur = 5; dot(c, p.x, p.y, p.s); return out(p, z); } },
  rain: { n: (z) => Math.min(220, z.w / 7 | 0), mk: (z, f) => ({ x: z.x + R() * (z.w + z.h * .2), y: f ? z.y - 30 : z.y + R() * z.h, v: 11 + R() * 8, s: 9 + R() * 14, a: .12 + R() * .2 }),
    dr(c, p, z) { p.y += p.v; p.x -= p.v * .18; c.shadowBlur = 0; c.strokeStyle = `rgba(175,200,245,${p.a})`; c.lineWidth = 1; c.beginPath(); c.moveTo(p.x, p.y); c.lineTo(p.x + p.s * .18, p.y - p.s); c.stroke(); return p.y - p.s > z.y + z.h; } },
  drop: { n: (z) => Math.min(70, z.w * z.h / 15000 | 0), mk: (z, f) => ({ x: z.x + R() * z.w, y: f ? z.y + R() * z.h * .35 : z.y + R() * z.h, r: 1.2 + R() * 2.8, v: 0, t: 40 + R() * 520, y0: 0, w: R() * TAU }),
    dr(c, p, z) {
      c.shadowBlur = 0;
      if (!p.v) { if (--p.t <= 0) { p.v = 1.5 + R() * 3.5; p.y0 = p.y; } }
      else {
        p.w += .15; p.y += p.v; p.x += Math.sin(p.w) * .3; const y1 = Math.max(p.y0, p.y - 170); const g = c.createLinearGradient(0, y1, 0, p.y); g.addColorStop(0, 'rgba(200,220,255,0)'); g.addColorStop(1, 'rgba(200,220,255,.24)');
        c.strokeStyle = g; c.lineWidth = p.r * .9; c.lineCap = 'round'; c.beginPath(); c.moveTo(p.x, y1); c.lineTo(p.x, p.y); c.stroke();
      }
      c.fillStyle = 'rgba(190,215,255,.3)'; dot(c, p.x, p.y, p.r); c.fillStyle = 'rgba(255,255,255,.6)'; dot(c, p.x - p.r * .3, p.y - p.r * .3, p.r * .3); return p.y > z.y + z.h + 10;
    } },
  wind: { mk: (z, f) => ({ x: f ? z.x - 30 : z.x + R() * z.w, y: z.y + z.h * (.2 + R() * .75), v: 3 + R() * 5, s: 8 + R() * 20, a: .07 + R() * .17, w: R() * TAU }),
    dr(c, p, z) { p.w += .03; p.x += p.v; p.y += Math.sin(p.w) * .25; c.shadowBlur = 0; c.strokeStyle = `rgba(240,210,140,${p.a})`; c.lineWidth = 1.2; c.beginPath(); c.moveTo(p.x, p.y); c.lineTo(p.x - p.s, p.y + 1); c.stroke(); return p.x - p.s > z.x + z.w; } },
  pix: { mk: (z, f) => { const s = 2 + (R() * 3 | 0); return { x: z.x + R() * z.w | 0, y: f ? z.y - 4 : z.y + R() * z.h, s, v: s * .22, w: R() * TAU, k: ['255,255,255', '255,212,0', '25,211,255', '255,42,79'][R() * 4 | 0] }; },
    dr(c, p, z) { p.w += .05; p.y += p.v; c.shadowBlur = 0; c.fillStyle = `rgba(${p.k},${Math.sin(p.w) > -.6 ? .85 : .25})`; c.fillRect(p.x, p.y | 0, p.s, p.s); return p.y > z.y + z.h; } },
  glint: { mk: (z) => ({ x: z.x + R() * z.w, y: z.y + R() * z.h, s: 3 + R() * 5, w: -R() * 6, v: .02 + R() * .03 }),
    dr(c, p, z, o, acc) { p.w += p.v; if (p.w < 0) return false; const a = Math.sin(p.w) ** 2; const s = p.s * a; const x = p.x; const y = p.y; c.shadowBlur = 0; c.fillStyle = `rgba(${acc},${a * .9})`; c.beginPath(); c.moveTo(x, y - s); c.quadraticCurveTo(x, y, x + s, y); c.quadraticCurveTo(x, y, x, y + s); c.quadraticCurveTo(x, y, x - s, y); c.quadraticCurveTo(x, y, x, y - s); c.fill(); return p.w > Math.PI; } },
  code: { n: (z) => z.w / 18 | 0, pre(c) { c.font = '14px Consolas,monospace'; c.textAlign = 'center'; c.shadowBlur = 0; },
    mk: (z, f, i) => ({ x: z.x + i * 18 + 9, y: f ? 0 : R() * z.h / 16, v: .1 + R() * .28, len: 8 + (R() * 16 | 0), g: Array.from({ length: 48 }, gl) }),
    dr(c, p, z, o, acc) {
      p.y += p.v; if (R() < .06) p.g[R() * 48 | 0] = gl(); const h = p.y | 0;
      for (let k = 0; k < p.len; k++) {
        const r = h - k; if (r < 0) break; const yy = z.y + r * 16; if (yy > z.y + z.h + 16) continue;
        c.fillStyle = k ? `rgba(${acc},${(1 - k / p.len) * .42})` : 'rgba(235,255,240,.85)'; c.fillText(p.g[r % 48], p.x, yy);
      }
      return (h - p.len) * 16 > z.h;
    } },
};
export const PARTICLE_KINDS = Object.keys(KINDS);
export const ZONES = ['rail', 'list', 'chat'];

// Theme -> systems: [kind, zones ('all' = every zone, or a list), count (0 = by the area of the zone), in front of the panels (1) or behind (0), options].
// The selectors of the sample map to zones: .rail -> rail, .side -> list, .chat -> chat, #app -> 'all'.
export const FX_TABLE = {
  inferno: [['ember', ['rail', 'list'], 42, 1]],
  heaven: [['spark', ['chat'], 34, 1]],
  medieval: [['dust', ['chat'], 26, 1]],
  cosmos: [['star', 'all', 0, 0], ['comet', ['chat'], 1, 0]],
  ocean: [['bubble', ['list', 'chat'], 26, 1]],
  sakura: [['petal', ['list', 'chat'], 24, 1]],
  term: [['code', 'all', 0, 0]],
  aurora: [['snow', ['list', 'chat'], 40, 1]],
  gold: [['glint', ['list', 'chat'], 12, 1]],
  meadow: [['pollen', ['list', 'chat'], 26, 1]],
  forest: [['firefly', ['list', 'chat'], 24, 1]],
  peaks: [['star', 'all', 0, 0, { top: .42 }]],
  rainy: [['rain', 'all', 0, 0], ['drop', ['chat'], 0, 0]],
  winter: [['snow', 'all', 150, 0], ['snow', ['list', 'chat'], 16, 1, { s: 1.5, vy: .45 }]],
  storm: [['rain', ['chat'], 0, 0]],
  castle: [['glint', ['chat'], 10, 1], ['ember', ['rail'], 10, 1]],
  nord: [['snow', 'all', 170, 0, { vx: -2.4, vy: .9, s: .5 }]],
  waste: [['wind', 'all', 60, 0]],
  arcade: [['pix', 'all', 90, 0]],
};

/**
 * The systems of a theme that draw in this zone: [{ kind, zones, n, front, opts }]. A system of 'all' is drawn in every zone
 * (each zone is isolated, so its layer sits above the zone's own background; the layer of the whole window, the shell, is not
 * isolated and lies under opaque panels, so it draws nothing). Its count is shared by the area of the zone.
 */
export function systemsFor(skin, zone) {
  const rows = Object.prototype.hasOwnProperty.call(FX_TABLE, skin) ? FX_TABLE[skin] : [];
  return rows
    .filter(([, zones]) => zone !== 'all' && (zones === 'all' || zones.includes(zone)))
    .map(([kind, zones, n, front, opts]) => ({ kind, zones, n, front: front ? 1 : 0, opts: opts || {} }));
}

/** How many particles of a system this zone holds: n shared by area for 'all', by the listed zones otherwise; 0 = by kind. */
export function countFor(sys, box, win) {
  if (!(box.w > 0 && box.h > 0)) return 0;
  const kind = KINDS[sys.kind];
  const opts = sys.opts || {};
  if (!sys.n) return Math.max(1, Math.min(kind.n ? kind.n(box, opts) : 1, 280));
  const share = sys.zones === 'all' ? Math.min(1, (box.w * box.h) / Math.max(1, win.w * win.h)) : 1 / sys.zones.length;
  return Math.max(1, Math.min(CAP, Math.round(sys.n * share)));
}

/** { kind, front, opts, box, P: [particles] } */
export function buildSystem(sys, box, win) {
  const k = KINDS[sys.kind];
  const opts = sys.opts || {};
  const n = countFor(sys, box, win);
  return { kind: sys.kind, front: sys.front ? 1 : 0, opts, box, P: Array.from({ length: n }, (_, i) => k.mk(box, false, i, opts)) };
}

/** One frame of a system on a context; acc is 'r,g,b'. A particle that left is born again at the edge. */
export function stepSystem(ctx, s, acc) {
  const k = KINDS[s.kind];
  if (k.pre) k.pre(ctx);
  for (let i = 0; i < s.P.length; i++) {
    if (k.dr(ctx, s.P[i], s.box, s.opts, acc)) s.P[i] = k.mk(s.box, true, i, s.opts);
  }
  ctx.shadowBlur = 0;
}
