// Stand-ins for the modules a big view pulls in (UI-HIDE-1 wiring tests): any name a view imports from a stubbed module
// is a store-like thing that holds `undefined` and can be called; the names a test cares about are given real values.
import { spyComponent } from './ui-harness.mjs';

export function anything() {
  const f = function () { return anything(); };
  f.subscribe = (cb) => { cb(undefined); return () => {}; };
  f.set = () => {};
  f.update = () => {};
  return new Proxy(f, {
    get(t, k) { if (k in t) return t[k]; if (k === 'then') return undefined; if (k === Symbol.toPrimitive) return () => ''; return anything(); },
    apply() { return anything(); },
  });
}

/** A module for globalThis.__stub: `values` are the names the test gives, everything else is `anything()`; a .svelte file is a spy. */
export function moduleOf(spec, values = {}) {
  const spy = spyComponent(spec);
  return new Proxy({}, {
    get(_t, k) {
      if (k in values) return values[k];
      if (k === 'default') return /\.svelte$/.test(spec) ? spy : anything();
      return anything();
    },
  });
}

import { SvelteComponent, init, safe_not_equal, create_slot, update_slot_base, get_all_dirty_from_scope, transition_in, transition_out } from 'svelte/internal';
/** A component that draws only its default slot, in place (a tooltip or a wrapper whose own look is not under test). */
export class Slot extends SvelteComponent {
  constructor(o) {
    super();
    init(this, o, (self, $$props, $$invalidate) => {
      let { $$slots = {}, $$scope } = $$props;
      self.$$set = ($$new) => { if ('$$scope' in $$new) $$invalidate(1, ($$scope = $$new.$$scope)); };
      return [$$slots, $$scope];
    }, (ctx) => {
      const slot = create_slot(ctx[0].default, ctx, ctx[1], null);
      return {
        c() { slot && slot.c(); },
        m(t, a) { slot && slot.m(t, a); },
        p(c, dirty) { if (slot && slot.p && dirty[0] & 2) update_slot_base(slot, ctx[0].default, c, c[1], get_all_dirty_from_scope(c[1]), null); },
        i(l) { transition_in(slot, l); },
        o(l) { transition_out(slot, l); },
        d(d) { slot && slot.d(d); },
      };
    }, safe_not_equal, {});
  }
}
