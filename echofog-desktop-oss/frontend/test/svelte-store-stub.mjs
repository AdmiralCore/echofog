export function writable(value) {
  const subs = new Set();
  return {
    set(v) { value = v; subs.forEach((f) => f(value)); },
    update(fn) { this.set(fn(value)); },
    subscribe(f) { subs.add(f); f(value); return () => subs.delete(f); },
  };
}
export function get(store) { let v; store.subscribe((x) => (v = x))(); return v; }
export function derived(stores, fn) {
  const list = Array.isArray(stores) ? stores : [stores];
  const out = writable(undefined);
  const upd = () => out.set(fn(Array.isArray(stores) ? list.map((s) => get(s)) : get(stores)));
  list.forEach((s) => s.subscribe(upd));
  return out;
}

// readable(value): a store that holds its value (the backdrop loop reads the reduced-motion flag)
export function readable(value) {
  return { subscribe(run) { run(value); return () => {}; } };
}
