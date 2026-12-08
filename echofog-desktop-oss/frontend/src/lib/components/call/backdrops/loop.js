import { readable } from 'svelte/store';
import { createOverlay } from '../../../overlayfn.js';

// One frame loop for every animated tile backdrop. 30 frames a second is plenty for a background
// (the screen may run at 144), and the loop stops when no backdrop is on screen.
//
// STREAM-FREEZE-2: each backdrop runs behind its own guard (overlayfn.js). Before, one backdrop that
// threw stopped the rest of the frame, and every frame after it, so the other tiles froze. Now a
// backdrop that throws, or keeps taking more than its frame budget, is switched off by itself; the
// others and the picture are not touched.
const FPS = 30;
const running = new Map(); // fn -> its guard
let raf = 0;
let last = 0;
/** The backdrops switched off, with the reason ('error' or 'budget'), for the diagnostics. */
export const faults = [];

function frame(now) {
    raf = running.size ? requestAnimationFrame(frame) : 0;
    const dt = (now - last) / 1000;
    if (dt < 1 / FPS - 0.004) return;
    last = now;
    for (const guard of running.values()) guard.frame(now / 1000, Math.min(dt, 0.1));
}

/** animate calls fn(t, dt) on every frame (seconds) until the returned function is called */
export function animate(fn) {
    const guard = createOverlay({
        name: fn.name || 'backdrop',
        draw: (t, dt) => fn(t, dt),
        onOff: (name, why) => faults.push({ name, why, at: Date.now() }),
    });
    running.set(fn, guard);
    if (!raf) {
        last = performance.now();
        raf = requestAnimationFrame(frame);
    }
    return () => running.delete(fn);
}

/** the system asks for less motion: backdrops show one still frame */
export const reducedMotion = readable(false, (set) => {
    const mq = typeof window !== 'undefined' && window.matchMedia ? window.matchMedia('(prefers-reduced-motion: reduce)') : null;
    if (!mq) return undefined;
    set(mq.matches);
    const changed = (e) => set(e.matches);
    mq.addEventListener('change', changed);
    return () => mq.removeEventListener('change', changed);
});
