import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join } from 'node:path';

// SEC-WV-1: the window has a content policy, a link never takes the window away, and the window cannot name a file on
// disk to send.

const html = readFileSync(new URL('../index.html', import.meta.url), 'utf8');
const csp = await import('../csp.mjs');

function metaCsp(doc) {
  const m = doc.match(/<meta\s+http-equiv="Content-Security-Policy"\s+content="([^"]+)"/i);
  return m ? m[1] : '';
}
const directives = (p) => Object.fromEntries(p.split(';').map((d) => d.trim()).filter(Boolean).map((d) => {
  const [k, ...v] = d.split(/\s+/);
  return [k, v];
}));

test('index.html carries the strict policy', () => {
  const p = metaCsp(html);
  assert.equal(p, csp.CSP, 'the meta tag holds exactly the production policy');
  const d = directives(p);
  assert.deepEqual(d['default-src'], ["'self'"]);
  assert.deepEqual(d['script-src'], ["'self'", 'blob:'], 'scripts: own files and the audio worklet blob only');
  assert.deepEqual(d['connect-src'], ["'self'"]);
  assert.deepEqual(d['object-src'], ["'none'"]);
  assert.deepEqual(d['base-uri'], ["'none'"]);
  assert.deepEqual(d['form-action'], ["'none'"]);
  assert.deepEqual(d['frame-src'], ["'none'"]);
  assert.ok(d['media-src'].includes('blob:'), 'clip previews play from blob:');
  assert.ok(!/unsafe-eval|\*/.test(p), 'no eval, no wildcard');
});

test('index.html has no inline script (script-src has no unsafe-inline)', () => {
  const scripts = [...html.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/gi)];
  assert.ok(scripts.length > 0);
  for (const [, attrs, body] of scripts) {
    assert.match(attrs, /\bsrc=/, 'every script is a file');
    assert.equal(body.trim(), '');
  }
});

test('only the dev server relaxes the policy', () => {
  const dev = csp.devCsp(csp.CSP);
  assert.match(directives(dev)['connect-src'].join(' '), /ws:\/\/localhost:\*/, 'Vite HMR');
  assert.doesNotMatch(csp.CSP, /localhost|ws:/);
  const plugin = csp.cspPlugin();
  assert.equal(plugin.apply, 'serve', 'the relaxation never reaches a build');
  assert.equal(metaCsp(plugin.transformIndexHtml(html)), dev);
  const vite = readFileSync(new URL('../vite.config.js', import.meta.url), 'utf8');
  assert.match(vite, /cspPlugin\(\)/);
});

test('a link to another origin opens in the system browser, never in the window', async () => {
  const { linkAction } = await import('../src/lib/navguard.js');
  const home = 'http://wails.localhost';
  assert.deepEqual(linkAction('http://example.com/a', home), { open: 'http://example.com/a' });
  assert.deepEqual(linkAction('https://example.com/', home), { open: 'https://example.com/' });
  assert.deepEqual(linkAction('javascript:alert(1)', home), { block: true });
  assert.deepEqual(linkAction('file:///C:/Windows/win.ini', home), { block: true });
  assert.deepEqual(linkAction('echofog://join/x', home), { block: true });
  assert.equal(linkAction('#top', home), null, 'own links stay');
  assert.equal(linkAction('/x', home), null);
});

test('the guard catches clicks the components leave alone', async () => {
  const { installNavGuard } = await import('../src/lib/navguard.js');
  const handlers = {};
  const opened = [];
  const doc = { addEventListener: (ev, fn) => { handlers[ev] = fn; } };
  installNavGuard({ document: doc, location: { origin: 'http://wails.localhost' } }, (u) => opened.push(u));
  const anchor = (href) => ({ closest: () => ({ getAttribute: () => href }) });
  const ev = (href, prevented = false) => ({ target: anchor(href), defaultPrevented: prevented, prevented: false, preventDefault() { this.prevented = true; } });

  const e1 = ev('http://example.com/');
  handlers.click(e1);
  assert.ok(e1.prevented, 'the window does not follow the link');
  assert.deepEqual(opened, ['http://example.com/']);

  const e2 = ev('http://example.com/', true); // a component already opened it
  handlers.click(e2);
  assert.equal(opened.length, 1, 'no second browser tab');

  const e3 = ev('http://example.com/');
  handlers.auxclick(e3);
  assert.ok(e3.prevented, 'a middle click does not open a window either');
});

test('main.js installs the guard', () => {
  const main = readFileSync(new URL('../src/main.js', import.meta.url), 'utf8');
  assert.match(main, /installNavGuard\(\)/);
});

function* walk(dir) {
  for (const n of readdirSync(dir)) {
    const p = join(dir, n);
    if (statSync(p).isDirectory()) yield* walk(p);
    else if (/\.(js|svelte)$/.test(n)) yield p;
  }
}

test('the window never sends a file by its path', () => {
  const root = new URL('../src', import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1');
  for (const f of walk(root)) {
    const src = readFileSync(f, 'utf8');
    assert.doesNotMatch(src, /\b(?:App|app\(\))\.Send(?:Group)?File\(/, `${f} calls a path-based send`);
    assert.doesNotMatch(src, /\bSend(?:Group)?File:\s*\(/, `${f} mocks a path-based send`);
  }
  const files = readFileSync(new URL('../src/lib/stores/files.js', import.meta.url), 'utf8');
  assert.match(files, /OfferDroppedFiles/);
  assert.match(files, /SendPickedFile/);
  assert.match(files, /SendPickedGroupFile/);
});
