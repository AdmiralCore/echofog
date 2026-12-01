// The run of freeze-stress.mjs: the real backdrop frame loop, driven by timers at 30 frames a second.
import { performance } from 'node:perf_hooks';

const FRAME_MS = 1000 / 30;

function pct(list, p) {
  if (!list.length) return 0;
  const s = list.slice().sort((a, b) => a - b);
  return s[Math.min(s.length - 1, Math.floor((p / 100) * s.length))];
}

function busy(ms) {
  const end = performance.now() + ms;
  let x = 0;
  while (performance.now() < end) x += 1;
  return x;
}

/** run({ seconds }): returns what each function drew, what the faults were, and the frame times. */
export async function run({ seconds = 600 } = {}) {
  let escaped = 0;
  const frameMs = [];
  const drawn = {};
  const timer = { until: 0 };
  let frameCount = 0;

  // the browser's frame clock, as timers: the loop asks for the next frame through this
  globalThis.requestAnimationFrame = (cb) => setTimeout(() => {
    const a = performance.now();
    try {
      cb(performance.now());
    } catch (_) {
      escaped++; // nothing should get here: each function runs behind its guard
    }
    frameMs.push(performance.now() - a);
  }, FRAME_MS);

  const { animate, faults } = await import('../frontend/src/lib/components/call/backdrops/loop.js');
  const start = performance.now();
  const elapsed = () => (performance.now() - start) / 1000;

  // the functions: three healthy ones, one that throws once after ten seconds, one that throws every
  // frame after five seconds, one that becomes heavy after twenty seconds
  const healthy = (name) => ({ [name]: () => { drawn[name] = (drawn[name] || 0) + 1; } })[name];
  const specs = [
    healthy('healthy-a'),
    healthy('healthy-b'),
    healthy('healthy-c'),
    { throwsOnce: { 'throws-once-at-10s': () => { drawn['throws-once-at-10s'] = (drawn['throws-once-at-10s'] || 0) + 1; if (elapsed() >= 10) throw new Error('boom'); } } },
  ];
  const stops = [];
  for (const s of specs) {
    if (typeof s === 'function') stops.push(animate(s));
    else stops.push(animate(Object.values(s.throwsOnce)[0]));
  }
  // the reference: a function that only counts the loop's frames; a healthy one must draw on every one of them
  stops.push(animate({ 'frame-counter': () => { frameCount++; } }['frame-counter']));
  stops.push(animate({ 'throws-every-frame-after-5s': (t) => { drawn['throws-every-frame-after-5s'] = (drawn['throws-every-frame-after-5s'] || 0) + 1; if (elapsed() >= 5) throw new Error('again'); } }['throws-every-frame-after-5s']));
  stops.push(animate({ 'heavy-after-20s': () => { drawn['heavy-after-20s'] = (drawn['heavy-after-20s'] || 0) + 1; if (elapsed() >= 20) busy(60); } }['heavy-after-20s']));

  await new Promise((resolve) => setTimeout(resolve, seconds * 1000));
  for (const stop of stops) stop();
  await new Promise((resolve) => setTimeout(resolve, 100));

  const frames = frameCount;
  return {
    seconds,
    frames,
    drawn,
    faults: faults.map((f) => ({ name: f.name, why: f.why })),
    escaped,
    frameMs: { p50: pct(frameMs, 50), p95: pct(frameMs, 95), max: Math.max(0, ...frameMs) },
    loopFrames: frameCount,
    healthyDrewEveryFrame: ['healthy-a', 'healthy-b', 'healthy-c'].every((n) => drawn[n] === frameCount),
    note: 'CPU load: freeze-stress.mjs starts one busy worker per spare core for the run',
    busyCheck: timer.until,
  };
}

export const cpuLoad = true;
