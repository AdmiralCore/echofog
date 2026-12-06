import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { fromWebLink } from '../src/lib/links.js';

// SPACE-WEBLINK-3b: the join page (site/join/index.html) is run here as a browser would, over a stub of
// the document, with a :3 invitation of about 2.2 thousand characters in its fragment. Nothing is
// published: the file is read from this repository.

const page = readFileSync(new URL('../../../site/join/index.html', import.meta.url), 'utf8');
const script = /<script>([\s\S]*)<\/script>/.exec(page)[1];

const data = Buffer.from(JSON.stringify({ g: 'ab'.repeat(32), c: { card: 'A'.repeat(1600) } })).toString('base64url');

function run(hash, language = 'en') {
  const els = {};
  const el = (id) => (els[id] ||= {
    id,
    hidden: true,
    textContent: '',
    attrs: {},
    classes: new Set(['hidden']),
    classList: {
      remove(c) { els[id].classes.delete(c); },
      add(c) { els[id].classes.add(c); },
      toggle(c) { if (els[id].classes.has(c)) { els[id].classes.delete(c); return false; } els[id].classes.add(c); return true; },
    },
    setAttribute(k, v) { els[id].attrs[k] = v; },
    addEventListener() {},
    scrollHeight: 0,
    clientHeight: 0,
    appendChild() {},
  });
  const document = {
    getElementById: el,
    createElement: () => el('li-' + Math.random()),
    createRange: () => ({ selectNodeContents() {} }),
    documentElement: {},
    execCommand: () => true,
  };
  const ctx = {
    document,
    location: { hash, reload() {} },
    navigator: { language },
    window: { addEventListener() {} },
    getSelection: () => ({ removeAllRanges() {}, addRange() {} }),
    setTimeout: () => 0,
  };
  vm.runInNewContext(script, ctx);
  return els;
}

const visible = (e) => !!e && !e.classes.has('hidden');

test('the page takes a :3 invitation of 2.2 thousand characters and hands the app the same data', () => {
  assert.ok(data.length > 2100, `length ${data.length}`);
  const els = run(`#group/v3_${data}`);
  const link = `echofog://group/v3_${data}`;
  assert.equal(els.open.attrs.href, link, 'the "open" button');
  assert.equal(els.link.textContent, link, 'the link shown for copying');
  assert.equal(els.title.textContent, 'You are invited to an EchoFog group');
  assert.ok(visible(els.ok) && visible(els.manual) && visible(els.secret), 'the page is shown as a group invitation');
  assert.ok(!visible(els.bad), 'it is not called a bad link');
  // and the app reads that link as the :3 invitation it was
  assert.equal(fromWebLink(els.open.attrs.href), `echofog-group:3:${data}`);
});

test('a :2 invitation and a link percent-encoded on the way pass the same', () => {
  const two = 'eyJ' + data.slice(3);
  assert.equal(run(`#group/${two}`).open.attrs.href, `echofog://group/${two}`);
  const els = run(`#${encodeURIComponent(`echofog://group/v3_${data}`)}`);
  assert.equal(els.open.attrs.href, `echofog://group/v3_${data}`);
});

test('text that is no invitation is not followed', () => {
  for (const bad of ['#group/v3_ab cd', '#group/', '#group/v3_' + data + '<x>', '#evil/v3_abc', '']) {
    const els = run(bad);
    assert.ok(visible(els.bad), JSON.stringify(bad.slice(0, 30)));
    assert.equal(els.open?.attrs.href, undefined, 'no link is made');
  }
});
