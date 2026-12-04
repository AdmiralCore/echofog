import { readable } from 'svelte/store';

/** The time, renewed twice a minute: only for texts like "5 min ago" to be drawn again; nothing is asked. */
export const minute = readable(Date.now(), (set) => {
  set(Date.now());
  const timer = setInterval(() => set(Date.now()), 30_000);
  return () => clearInterval(timer);
});
