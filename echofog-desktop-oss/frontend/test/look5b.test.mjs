import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { compile } from 'svelte/compiler';

// LOOK-5b: the returns of the acceptance of LOOK-5 and LOOK-6.
//  - the background of the whole window shows through in "Chats": the see-through rule of lookbg.css is not weaker than the
//    scoped rule of the view that paints the panel (measured on the compiled style, which counts a scoped class three times);
//  - the files of the backgrounds really go (colour, theme, reset), the choice is written after the file is kept, a picture keeps
//    its alpha, the upgrade creates the store; the video is checked by canPlayFile and the layer by shouldPlay.

const src = (p) => readFileSync(new URL('../src/' + p, import.meta.url), 'utf8');

// ---- a small IndexedDB: what bgfiles.js uses of it, and the points where it can fail
const lab = { data: new Map(), created: [], puts: [], deletes: [], failPut: false, upgraded: false };
globalThis.indexedDB = {
  open() {
    const r = {};
    queueMicrotask(() => {
      r.result = {
        createObjectStore: (n) => lab.created.push(n),
        close() {},
        transaction() {
          const tx = {};
          const done = (fn) => queueMicrotask(() => { fn(); if (tx.oncomplete) tx.oncomplete(); });
          tx.objectStore = () => ({
            put(v, k) {
              const q = {};
              lab.puts.push(k);
              queueMicrotask(() => {
                if (lab.failPut) { tx.error = new Error('disk full'); if (tx.onerror) tx.onerror(); } else { lab.data.set(k, v); q.result = k; if (tx.oncomplete) tx.oncomplete(); }
              });
              return q;
            },
            get(k) { const q = {}; done(() => { q.result = lab.data.get(k); }); return q; },
            delete(k) { const q = {}; lab.deletes.push(k); done(() => { lab.data.delete(k); }); return q; },
          });
          return tx;
        },
      };
      if (!lab.upgraded) { lab.upgraded = true; if (r.onupgradeneeded) r.onupgradeneeded(); }
      if (r.onsuccess) r.onsuccess();
    });
    return r;
  },
};
const idle = async () => { for (let i = 0; i < 30; i++) await new Promise((r) => setImmediate(r)); };

// ---- a canvas, a picture and a video that record what is asked of them
const canvasLog = { calls: [], blob: null };
const videoLab = { mode: 'ok', width: 640, revoked: 0 };
globalThis.createImageBitmap = async () => ({ width: 4000, height: 3000, close() {} });
globalThis.URL.createObjectURL = () => 'blob:fake';
globalThis.URL.revokeObjectURL = () => { videoLab.revoked++; };
globalThis.document = {
  createElement(tag) {
    if (tag === 'canvas') {
      return {
        width: 0,
        height: 0,
        getContext: () => ({ drawImage: (...a) => canvasLog.calls.push(['draw', ...a]), fillRect: () => canvasLog.calls.push(['fill']), fillStyle: '' }),
        toBlob(cb, type, q) { canvasLog.blob = { type, q, w: this.width, h: this.height }; cb({ size: 1, type }); },
      };
    }
    const ev = {};
    return {
      muted: false,
      preload: '',
      videoWidth: videoLab.width,
      addEventListener(n, f) { ev[n] = f; },
      removeAttribute() {},
      load() {},
      set src(_) { queueMicrotask(() => { if (videoLab.mode === 'ok' && ev.canplay) ev.canplay(); else if (videoLab.mode === 'error' && ev.error) ev.error(); }); },
    };
  },
};
const storage = new Map();
globalThis.localStorage = { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) };

const B = await import('../src/lib/bgfiles.js');
const Z = await import('../src/lib/stores/zones.js');
const { get } = await import('svelte/store');

const reset = async () => { Z.resetZones(); await idle(); lab.data.clear(); lab.created.length = 0; lab.puts.length = 0; lab.deletes.length = 0; lab.failPut = false; canvasLog.calls.length = 0; canvasLog.blob = null; videoLab.mode = 'ok'; videoLab.width = 640; videoLab.revoked = 0; storage.clear(); };

// ---------------------------------------------------------------- the background of the whole window shows through
const css = (path) => compile(src(path), { css: true, filename: path }).css.code;
function rulesOf(text) {
  const out = [];
  for (const m of text.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    for (const s of m[1].split(',')) out.push({ sel: s.trim(), body: m[2] });
  }
  return out;
}
function spec(sel) {
  sel = sel.replace(/:where\([^)]*\)/g, '').replace(/:has\(([^)]*)\)/g, '');
  const attrs = (sel.match(/\[[^\]]*\]/g) || []).length;
  sel = sel.replace(/\[[^\]]*\]/g, '');
  const ids = (sel.match(/#[\w-]+/g) || []).length;
  const cls = (sel.match(/\.[\w-]+/g) || []).length;
  const pse = (sel.match(/:(?!:)[\w-]+/g) || []).length;
  const tags = (sel.replace(/::?[\w-]+(\([^)]*\))?/g, '').replace(/[.#][\w-]+/g, '').match(/(^|[\s>+~])[a-z][\w-]*/gi) || []).length;
  return [ids, cls + attrs + pse, tags];
}
const cmp = (a, b) => { for (let i = 0; i < 3; i++) if (a[i] !== b[i]) return a[i] - b[i]; return 0; };
const lastCompound = (sel) => sel.split(/\s*[>+~]\s*|\s+/).pop().replace(/\[[^\]]*\]/g, '').replace(/:[\w-]+(\([^)]*\))?/g, '');
const base = (c) => c.replace(/\.svelte-[\w-]+/g, '');

test('lookbg.css: every panel it makes see-through beats the rule that paints that panel in its view (compiled, scoped classes counted)', () => {
  const lookbg = rulesOf(src('lookbg.css')).filter((r) => /html\[data-userbg\]/.test(r.sel) && /background:/.test(r.body));
  const views = { 'lib/views/Chats.svelte': ['aside', 'section'], 'lib/views/Shell.svelte': ['nav'] };
  let checked = 0;
  for (const [file, tags] of Object.entries(views)) {
    const scoped = rulesOf(css(file)).filter((r) => /(^|;|\s)background:/.test(r.body) && tags.includes(base(lastCompound(r.sel))));
    for (const tag of tags) {
      const mine = lookbg.filter((r) => base(lastCompound(r.sel)) === tag);
      const theirs = scoped.filter((r) => base(lastCompound(r.sel)) === tag);
      if (!theirs.length) continue;
      assert.ok(mine.length, `${file}: lookbg.css has a rule for ${tag}`);
      for (const t of theirs) for (const m of mine) {
        assert.ok(cmp(spec(m.sel), spec(t.sel)) >= 0, `${file}: "${m.sel}" ${spec(m.sel)} is weaker than "${t.sel}" ${spec(t.sel)}`);
        checked++;
      }
    }
  }
  assert.ok(checked >= 3, `compared ${checked} pairs`);
});

test('lookbg.css keeps its gates: the prefix of the rail rule, the isolation of the parents of a layer, the see-through rules only under an own background', () => {
  const s = src('lookbg.css');
  assert.match(s, /html\[data-userbg\] \.shell > nav/);
  assert.match(s, /\.shell:has\(> \.look-layers\[data-ubg\]\)[\s\S]*?isolation:\s*isolate/);
  for (const r of rulesOf(s).filter((x) => /background:/.test(x.body))) assert.match(r.sel, /data-userbg|data-look-float/, r.sel);
});

// ---------------------------------------------------------------- the files of the backgrounds
test('the store of files is created by the upgrade, once, under the name the code reads', async () => {
  await reset();
  lab.upgraded = false; // a fresh database
  await B.putBg('chat', { size: 1 });
  await B.putBg('rail', { size: 1 });
  assert.deepEqual(lab.created, ['bg']);
  assert.ok(lab.data.has('bg-chat'));
});

test('clearZone and resetZones delete the kept files', async () => {
  await reset();
  lab.data.set('bg-chat', { size: 1 });
  lab.data.set('bg-rail', { size: 1 });
  Z.setZonePart('chat', { type: 'image' });
  await Z.clearZone('chat');
  assert.equal(get(Z.zones).zones.chat.type, 'theme');
  assert.equal(lab.data.has('bg-chat'), false, 'clearZone');
  assert.equal(lab.data.has('bg-rail'), true, 'another window keeps its file');
  lab.data.set('bg-all', { size: 1 });
  lab.data.set('bg-list', { size: 1 });
  Z.resetZones();
  await idle();
  assert.deepEqual([...lab.data.keys()], [], 'resetZones');
});

test('a colour or a scene replaces the picture of the window: the old file goes', async () => {
  await reset();
  lab.data.set('bg-list', { size: 1 });
  Z.setZoneColor('list', '#112233');
  await idle();
  assert.equal(lab.data.has('bg-list'), false);
  lab.data.set('bg-list', { size: 1 });
  Z.setZoneScene('list', 'aurora');
  await idle();
  assert.equal(lab.data.has('bg-list'), false);
});

test('a picture is kept first and chosen after: a failed write leaves the window as it was, the choice never runs ahead of its file', async () => {
  await reset();
  lab.failPut = true;
  await assert.rejects(Z.setZoneImage('list', { name: 'a.png', type: 'image/png' }));
  assert.equal(get(Z.zones).zones.list.type, 'theme');
  lab.failPut = false;
  const seen = [];
  const un = Z.zones.subscribe((v) => seen.push([v.zones.list.type, lab.data.has('bg-list')]));
  await Z.setZoneImage('list', { name: 'a.png', type: 'image/png' });
  un();
  assert.deepEqual(seen[seen.length - 1], ['image', true]);
  assert.ok(!seen.some(([t, has]) => t === 'image' && !has), 'the choice was written before the file');
  assert.equal(get(Z.zones).zones.list.name, 'a.png');
});

test('a picture is made smaller: JPEG at 0.88 for photos, and a picture with alpha (PNG, GIF) stays PNG so that it gets no black background', async () => {
  await reset();
  await B.shrinkImage({ type: 'image/jpeg' });
  assert.deepEqual([canvasLog.blob.type, canvasLog.blob.q, canvasLog.blob.w, canvasLog.blob.h], ['image/jpeg', 0.88, 2560, 1920]);
  for (const t of ['image/png', 'image/gif']) {
    await B.shrinkImage({ type: t });
    assert.equal(canvasLog.blob.type, 'image/png', t);
  }
  await B.shrinkImage({ type: 'image/webp' });
  assert.equal(canvasLog.blob.type, 'image/webp');
  assert.ok(!canvasLog.calls.some((c) => c[0] === 'fill'), 'nothing is painted under the picture');
});

// ---------------------------------------------------------------- the video
test('canPlayFile: true only when the window reaches canplay with a picture; a decode error, no picture or silence is false; the address is released', async () => {
  await reset();
  assert.equal(await B.canPlayFile({ size: 1 }), true);
  assert.equal(videoLab.revoked, 1);
  videoLab.width = 0;
  assert.equal(await B.canPlayFile({ size: 1 }), false, 'no picture (audio only, or HEVC)');
  videoLab.width = 640;
  videoLab.mode = 'error';
  assert.equal(await B.canPlayFile({ size: 1 }), false);
  videoLab.mode = 'silent';
  assert.equal(await B.canPlayFile({ size: 1 }, 20), false, 'timeout');
  assert.equal(videoLab.revoked, 4);
});

test('setZoneVideo: a file the window cannot play is refused before anything is kept; a playable one is kept and then chosen', async () => {
  await reset();
  const file = { type: 'video/mp4', size: 1000, name: 'v.mp4' };
  videoLab.mode = 'error';
  await assert.rejects(Z.setZoneVideo('chat', file), /play/);
  assert.equal(lab.puts.length, 0);
  assert.equal(get(Z.zones).zones.chat.type, 'theme');
  videoLab.mode = 'ok';
  await Z.setZoneVideo('chat', file);
  assert.equal(get(Z.zones).zones.chat.type, 'video');
  assert.ok(lab.data.has('bg-chat'));
  await assert.rejects(Z.setZoneVideo('chat', { type: 'video/avi', size: 5 }), /format/);
  await assert.rejects(Z.setZoneVideo('chat', { type: 'video/mp4', size: B.MAX_VIDEO + 1 }), /size/);
});

// ---------------------------------------------------------------- the layer
test('ThemeLayers: the stop rules reach the layer, the address and the pending read are dropped on destroy, the layer redraws when the file changes', () => {
  const s = src('lib/components/ThemeLayers.svelte');
  assert.match(s, /shouldPlay\(\{\s*hidden,\s*level:\s*\$level,\s*inCall:\s*\$isCallActive,\s*visible\s*\}\)/);
  assert.match(s, /\$:\s*bgKey = [^;]*\$bgVersion/);
  assert.match(s, /\$:\s*pull\(bgKey\)/); // LOOK-VIDEO-1: the type and the version, not every touch of the zone
  const destroy = s.match(/onDestroy\(\(\) => \{([\s\S]*?)\n  \}\);/)[1];
  assert.match(destroy, /token\+\+/);
  assert.match(destroy, /drop\(\)/);
  assert.match(s, /function drop\(\) \{[^}]*URL\.revokeObjectURL\(url\)/);
  assert.match(s, /if \(mine !== token\) return;/);
  const c = css('lib/components/ThemeLayers.svelte');
  assert.match(c, /\.own[^{]*::after\s*\{[^}]*background:\s*black;[^}]*opacity:\s*var\(--dim/);
  assert.match(c, /(img|video|canvas)[^{]*\{[^}]*filter:\s*blur\(var\(--blur/);
  assert.match(c, /\.own[^{]*\{[^}]*z-index:\s*-1/);
});

test('the file inputs are cleared after a choice, so that the same file can be chosen again', () => {
  const s = src('lib/features/look/WindowsTab.svelte');
  assert.equal((s.match(/e\.currentTarget\.value = ''/g) || []).length, 2);
});
