import { test } from 'node:test';
import assert from 'node:assert/strict';
import { percentile, parseVmafLog, secondMeans, parseFrameCSV, summarize } from './vmaf-lib.mjs';

test('percentile: nearest rank on a sorted copy, input untouched', () => {
  const a = [5, 1, 4, 2, 3];
  assert.equal(percentile(a, 0), 1);
  assert.equal(percentile(a, 50), 3);
  assert.equal(percentile(a, 100), 5);
  assert.deepEqual(a, [5, 1, 4, 2, 3]);
  assert.ok(Number.isNaN(percentile([], 50)));
});

test('parseVmafLog reads the per-frame score in libvmaf json order', () => {
  const log = { frames: [{ frameNum: 0, metrics: { vmaf: 90.5 } }, { frameNum: 1, metrics: { vmaf: 80 } }] };
  assert.deepEqual(parseVmafLog(log), [90.5, 80]);
  assert.throws(() => parseVmafLog({}), /frames/);
});

test('secondMeans: mean of each full second, the partial tail dropped', () => {
  const v = [...Array(60).fill(90), ...Array(60).fill(70), ...Array(30).fill(10)];
  assert.deepEqual(secondMeans(v, 60), [90, 70]);
  assert.deepEqual(secondMeans([1, 2, 3], 60), []);
});

test('parseFrameCSV reads the encoder bench rows', () => {
  const rows = parseFrameCSV('frame,bytes,type,layer,qp,took_ms\n0,150000,I,0,30,5.5\n1,20000,P,1,34,4.0\n');
  assert.deepEqual(rows, [
    { frame: 0, bytes: 150000, type: 'I', layer: 0, qp: 30, tookMs: 5.5 },
    { frame: 1, bytes: 20000, type: 'P', layer: 1, qp: 34, tookMs: 4 },
  ]);
  assert.throws(() => parseFrameCSV('a,b\n1,2\n'), /header/);
});

test('summarize: the table row — the second-by-second minimum sees a pulse the mean hides', () => {
  const fps = 60;
  // 10 s: nine seconds at 95, one second at 60
  const vmaf = [...Array(9 * fps).fill(95), ...Array(fps).fill(60)];
  const rows = [];
  for (let i = 0; i < 10 * fps; i++) {
    const idr = i % 120 === 0;
    rows.push({ frame: i, bytes: idr ? 150000 : 20000, type: idr ? 'I' : 'P', layer: 0, qp: 30 + (i % 10), tookMs: 4 + (i % 20) / 10 });
  }
  const s = summarize({ vmaf, fps, rows, kbps: 12000 });
  assert.equal(s.frames, 600);
  assert.ok(Math.abs(s.vmafMean - 91.5) < 1e-9);
  assert.equal(s.vmafP5, 60);
  assert.equal(s.vmafMinSec, 60);
  assert.equal(s.qpMean, 34.5);
  assert.equal(s.qpP95, 39);
  assert.ok(Math.abs(s.idrMs - 100) < 1e-9); // 150000 B = 1.2 Mbit = 100 ms at 12 Mbit/s
  assert.equal(s.idrCount, 5);
  assert.equal(s.tookP95, 5.9);
  assert.ok(Math.abs(s.mbps - ((5 * 150000 + 595 * 20000) * 8) / 10 / 1e6) < 1e-9);
});

test('summarize: no QP reported leaves the QP columns null; frame counts must match', () => {
  const rows = [{ frame: 0, bytes: 1000, type: 'I', layer: 0, qp: 0, tookMs: 1 }];
  const s = summarize({ vmaf: [90], fps: 60, rows, kbps: 1000 });
  assert.equal(s.qpMean, null);
  assert.throws(() => summarize({ vmaf: [90, 91], fps: 60, rows, kbps: 1000 }), /frames/);
});

test('ffmpegArgs: rate on the raw stream, reference scaled bicubic to the encoding size, model by name', async () => {
  const { ffmpegArgs } = await import('./vmaf-compare.mjs');
  const a = ffmpegArgs({ ref: 'r.mkv', h264: 'x.h264', w: 2560, h: 1440, fps: 144, model: 'vmaf_v0.6.1', logName: 'log.json' });
  assert.deepEqual(a.slice(0, 5), ['-v', 'error', '-framerate', '144', '-i']);
  const g = a[a.indexOf('-filter_complex') + 1];
  assert.match(g, /\[1:v\]setparams=[^,]*,scale=2560:1440:flags=bicubic,format=yuv420p,setpts=N\/\(144\*TB\)\[r\]/);
  assert.match(g, /\[0:v\]setparams=[^,]*,format=yuv420p,setpts=N\/\(144\*TB\)\[d\]/);
  assert.match(g, /libvmaf=log_fmt=json:log_path=log\.json:n_threads=8:model=version=vmaf_v0\.6\.1/);
});

test('summarize counts the frames the encoder gave empty: a lost frame shifts a pairing by one and must be seen', () => {
  const rows = [
    { frame: 0, bytes: 1000, type: 'I', layer: 0, qp: 30, tookMs: 1 },
    { frame: 1, bytes: 0, type: 'P', layer: 0, qp: 0, tookMs: 1 },
    { frame: 2, bytes: 500, type: 'P', layer: 0, qp: 31, tookMs: 1 },
  ];
  assert.equal(summarize({ vmaf: [90, 90, 90], fps: 60, rows, kbps: 1000 }).emptyFrames, 1);
});

test('ffmpegArgs: both sides get the same colour tags before anything else, so ffmpeg compares the planes and converts nothing', async () => {
  const { ffmpegArgs } = await import('./vmaf-compare.mjs');
  const a = ffmpegArgs({ ref: 'r.mkv', h264: 'x.h264', w: 1920, h: 1080, fps: 60, model: 'vmaf_v0.6.1', logName: 'log.json' });
  const graph = a[a.indexOf('-filter_complex') + 1];
  const tags = 'setparams=range=tv:colorspace=bt709:color_primaries=bt709:color_trc=bt709,';
  assert.ok(graph.startsWith('[0:v]' + tags), graph);
  assert.ok(graph.includes('[1:v]' + tags), graph);
});
