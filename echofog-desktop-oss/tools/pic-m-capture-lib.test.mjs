import { test } from 'node:test';
import assert from 'node:assert/strict';
import { parseCaptureArgs, frameCount } from './pic-m-capture-lib.mjs';

const ok = ['--url', 'http://localhost:5311', '--kind', 'chat', '--size', '2560x1440', '--fps', '144', '--out', 'D:/c/chat.mkv'];

test('parseCaptureArgs reads the capture, defaults ten seconds', () => {
  assert.deepEqual(parseCaptureArgs(ok), { url: 'http://localhost:5311', kind: 'chat', width: 2560, height: 1440, fps: 144, seconds: 10, out: 'D:/c/chat.mkv' });
  assert.equal(parseCaptureArgs([...ok, '--seconds', '2']).seconds, 2);
  assert.equal(frameCount(parseCaptureArgs(ok)), 1440);
});

test('parseCaptureArgs refuses what it cannot capture', () => {
  assert.throws(() => parseCaptureArgs([]), /--url/);
  assert.throws(() => parseCaptureArgs(ok.map((x) => (x === 'chat' ? 'desktop' : x))), /kind/);
  assert.throws(() => parseCaptureArgs(ok.map((x) => (x === '2560x1440' ? '2560' : x))), /size/);
  assert.throws(() => parseCaptureArgs(ok.map((x) => (x === '144' ? '0' : x))), /fps/);
  assert.throws(() => parseCaptureArgs([...ok, '--screen', '1']), /unknown/);
});

test('only a page on this computer is captured: never a site, never a screen', () => {
  assert.throws(() => parseCaptureArgs(ok.map((x) => (x.startsWith('http') ? 'https://example.com' : x))), /localhost/);
});

test('a build of the mock preview opens as a file: no server', () => {
  const a = parseCaptureArgs(ok.map((x) => (x.startsWith('http') ? 'file:///D:/clips/ui/index.html' : x)));
  assert.equal(a.url, 'file:///D:/clips/ui/index.html');
});
