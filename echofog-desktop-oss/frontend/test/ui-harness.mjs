// A fake DOM, a fake clock and spy components: enough to mount a compiled Svelte 3 component under `node --test`
// (MSG-AVA-1 wiring tests). Nothing here is part of the app.
import { SvelteComponent, init, safe_not_equal, flush, insert, element, detach } from 'svelte/internal';

class Text { constructor(d) { this.nodeType = 3; this.data = String(d); this.parentNode = null; } get nextSibling() { return sib(this); } }
const sib = (n) => (n.parentNode ? n.parentNode.childNodes[n.parentNode.childNodes.indexOf(n) + 1] || null : null);

class El {
  constructor(tag) {
    this.nodeType = 1; this.tagName = tag.toUpperCase(); this.attrs = {}; this.childNodes = []; this.parentNode = null; this.handlers = {};
    this.cls = new Set();
    const self = this;
    this.classList = { add: (c) => self.cls.add(c), remove: (c) => self.cls.delete(c), contains: (c) => self.cls.has(c) };
    this.styleProps = {};
    this.style = { setProperty: (k, v) => { self.styleProps[k] = v; }, removeProperty: (k) => { delete self.styleProps[k]; } };
  }
  get nextSibling() { return sib(this); }
  get firstChild() { return this.childNodes[0] || null; }
  get lastChild() { return this.childNodes[this.childNodes.length - 1] || null; }
  set className(v) { this.cls = new Set(String(v).split(/\s+/).filter(Boolean)); }
  get className() { return [...this.cls].join(' '); }
  set textContent(v) { this.childNodes = [new Text(v)]; this.childNodes[0].parentNode = this; }
  setAttribute(k, v) { if (k === 'class') this.className = v; else this.attrs[k] = String(v); }
  getAttribute(k) { return k === 'class' ? this.className : this.attrs[k] ?? null; }
  removeAttribute(k) { if (k === 'class') this.cls.clear(); else delete this.attrs[k]; }
  appendChild(n) { return this.insertBefore(n, null); }
  insertBefore(n, ref) {
    if (n.parentNode) n.parentNode.removeChild(n);
    const at = ref ? this.childNodes.indexOf(ref) : -1;
    if (at < 0) this.childNodes.push(n); else this.childNodes.splice(at, 0, n);
    n.parentNode = this;
    return n;
  }
  removeChild(n) { const at = this.childNodes.indexOf(n); if (at >= 0) this.childNodes.splice(at, 1); n.parentNode = null; return n; }
  addEventListener(ev, fn) { (this.handlers[ev] ||= []).push(fn); }
  removeEventListener(ev, fn) { this.handlers[ev] = (this.handlers[ev] || []).filter((f) => f !== fn); }
  get isConnected() { return true; }
}
export function installDom() {
  globalThis.document = { createElement: (t) => new El(t), createTextNode: (d) => new Text(d), createComment: (d) => new Text(d), documentElement: new El('html') };
  globalThis.window = Object.assign(globalThis.window || {}, { parent: { document: {} }, addEventListener() {}, removeEventListener() {} });
  globalThis.getComputedStyle = () => ({ position: 'relative' });
}

export const all = (n, pred, out = []) => { if (n.nodeType === 1) { if (pred(n)) out.push(n); n.childNodes.forEach((c) => all(c, pred, out)); } return out; };
export const byClass = (n, c) => all(n, (e) => e.cls.has(c));
export const byTag = (n, t) => all(n, (e) => e.tagName === t.toUpperCase());

/** A fake clock: setTimeout and performance.now move only when the test advances them. */
export function fakeClock() {
  let now = 1000, seq = 0;
  const timers = new Map();
  globalThis.performance = { now: () => now };
  globalThis.setTimeout = (fn, ms = 0) => { timers.set(++seq, { at: now + ms, fn }); return seq; };
  globalThis.clearTimeout = (id) => { timers.delete(id); };
  return {
    now: () => now,
    advance(ms) {
      const end = now + ms;
      for (;;) {
        const due = [...timers.entries()].filter(([, t]) => t.at <= end).sort((a, b) => a[1].at - b[1].at)[0];
        if (!due) break;
        timers.delete(due[0]);
        now = Math.max(now, due[1].at);
        due[1].fn();
        flush();
      }
      now = end;
      flush();
    },
  };
}

/** A component that draws nothing but a marker: stands for the parts of a tile that are not under test. */
export function spyComponent(tag = 'spy') {
  return class extends SvelteComponent {
    constructor(o) {
      super();
      let el;
      init(this, o, () => [], () => ({
        c() { el = element('i'); el.setAttribute('data-spy', tag); },
        m(t, a) { insert(t, el, a); },
        p() {}, i() {}, o() {}, d(d) { if (d) detach(el); },
      }), safe_not_equal, {});
    }
  };
}

const mounted = [];
export function mount(Comp, props = {}) {
  const target = new El('div');
  const c = new Comp({ target, props });
  mounted.push(c);
  flush();
  return { target, component: c, set: (p) => { c.$set(p); flush(); }, destroy: () => c.$destroy() };
}
/** Takes every mounted component down, so that one test does not hear the stores of the next. */
export function unmountAll() { while (mounted.length) mounted.pop().$destroy(); }
export { flush };
