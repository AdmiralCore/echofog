import assert from 'node:assert/strict';
import test from 'node:test';
import { CELLS, TODAY, benchEnv, matrix, ordered, p5At, pacerPeriods, parseTiming, rank, runName, summaryRow, variants } from './enc-rc-lib.mjs';

const base = { vbv: '6f', multipass: 0, layers: 3, preset: 'p4' };

test('matrix: every buffer x second pass x layers x preset once, the stream of today among them', () => {
  const m = matrix();
  assert.equal(m.length, 4 * 3 * 2 * 3);
  assert.equal(new Set(m.map((c) => c.id)).size, m.length);
  assert.ok(m.some((c) => c.vbv === '6f' && c.multipass === 0 && c.layers === 3 && c.preset === 'p4'));
  assert.deepEqual(CELLS.map((c) => c.clip + ' ' + c.scenario), ['game3d 1080p60@8', 'game3d 1440p60@20', 'cuts 1080p60@8', 'cuts 1440p60@20']);
});

test('benchEnv: the choices as the Go bench reads them, a keyframe every 10 s', () => {
  const e = benchEnv({ vbv: '200', multipass: 2, layers: 1, preset: 'p5', keyScale: 3 });
  assert.equal(e.ECHOFOG_ENC_BENCH_BUFFER, '200');
  assert.equal(e.ECHOFOG_ENC_BENCH_MULTIPASS, '2');
  assert.equal(e.ECHOFOG_ENC_BENCH_LAYERS, '1');
  assert.equal(e.ECHOFOG_NV_PRESET, 'p5');
  assert.equal(e.ECHOFOG_ENC_BENCH_KEYSCALE, '3');
  assert.equal(e.ECHOFOG_ENC_BENCH_IDR, '10s');
  assert.equal(benchEnv(base).ECHOFOG_ENC_BENCH_KEYSCALE, '');
});

test('pacerPeriods: a frame of 2.5 average frames takes the pacer one frame period', () => {
  // 12 Mbit/s at 60 fps: an average frame is 25000 bytes; the pacer sends at 2.5 times the bitrate
  assert.equal(pacerPeriods(62500, 12000, 60), 1);
  assert.equal(pacerPeriods(125000, 12000, 60), 2);
});

test('summaryRow: p99 of the frame sizes without the first keyframe, the largest frame beside it', () => {
  const rows = Array.from({ length: 200 }, (_, i) => ({ frame: i, bytes: i === 0 ? 1_000_000 : i < 4 ? 125000 : 25000 }));
  const s = summaryRow(rows, 12000, 60);
  assert.equal(s.p99Periods, 2);
  assert.equal(s.maxPeriods, 2);
});

test('rank: p5 gain over today counts, but not what spends over the target, falls behind in time or sends too large frames', () => {
  const cell = (p5, o = {}) => ({ vmafP5: p5, vmafMean: 90, mbps: 8, kbps: 8000, p99Periods: 1.5, latP95: 8, fps: 60, ...o });
  const runs = {
    today: [cell(60), cell(70)],
    good: [cell(66), cell(74)],
    small: [cell(62), cell(72)],
    greedy: [cell(80, { mbps: 9 }), cell(90)],
    slow: [cell(80, { latP95: 20 }), cell(90)],
    bursty: [cell(80, { p99Periods: 2.4 }), cell(90)],
  };
  const r = rank(runs, 'today');
  assert.deepEqual(r.filter((x) => x.ok).map((x) => x.id), ['good', 'small', 'today']);
  assert.equal(r[0].gain, 5);
  assert.equal(r[0].worst, 4);
  assert.deepEqual(r.filter((x) => !x.ok).map((x) => x.why).sort(), ['bitrate', 'frame size', 'latency']);
});

test('parseTiming: the latency, the rate out and the full-encoder count of a timing run', () => {
  const t = parseTiming('    x.go:9: TIMING 1920x1080@60 load=32 pace=true: 300 frames, out 59.9 fps, latency p50 7.2 p95 7.5 max 9.0 ms, source p95 0.1 ms, late p95 0.0 ms, found full 2, in flight max 3');
  assert.deepEqual(t, { outFps: 59.9, latP50: 7.2, latP95: 7.5, latMax: 9, blocked: 2 });
  assert.equal(parseTiming('FAIL'), null);
});

test('rank: the bitrate that counts is that of the picture, filler left out', () => {
  const cell = (p5, mbps, pictureMbps) => ({ vmafP5: p5, mbps, pictureMbps, kbps: 8000, p99Periods: 1, latP95: 8, fps: 60 });
  const r = rank({ today: [cell(60, 8, 7.4)], padded: [cell(65, 9, 8.0)], greedy: [cell(70, 9, 9)] }, 'today');
  assert.deepEqual(r.map((x) => [x.id, x.ok]), [['padded', true], ['today', true], ['greedy', false]]);
});

test('ordered: the stream of today, its one-layer twin, then 1 against 3 layers at every rate buffer before anything else', () => {
  const o = ordered(matrix());
  assert.equal(o.length, matrix().length);
  assert.equal(o[0].id, TODAY);
  assert.deepEqual([o[1].layers, o[1].vbv, o[1].multipass, o[1].preset], [1, '6f', 0, 'p4']);
  const first = o.slice(0, 8);
  assert.ok(first.every((c) => c.preset === 'p4' && c.multipass === 0));
  for (let i = 0; i < 8; i += 2) assert.deepEqual([first[i].vbv, first[i].layers + first[i + 1].layers], [first[i + 1].vbv, 4]);
});

test('p5At: the p5 of a configuration at a bitrate of the picture, between its runs on a logarithmic scale', () => {
  const points = [{ pictureMbps: 8.8, vmafP5: 72 }, { pictureMbps: 8, vmafP5: 70 }];
  const mid = p5At(points, Math.sqrt(8 * 8.8));
  assert.ok(Math.abs(mid.p5 - 71) < 1e-9 && !mid.extrapolated);
  const below = p5At(points, 8 / 1.1);
  assert.ok(Math.abs(below.p5 - 68) < 1e-9 && below.extrapolated);
  assert.ok(Math.abs(below.per10 - 2) < 1e-9, 'what +10 % of bitrate buys');
  assert.equal(p5At([points[0]], 8), null);
});

test('runName: a run at another bitrate has a name of its own', () => {
  assert.equal(runName('v6f-mp0-l1-p4', 'cuts', '1080p60@8', 2, 1), 'v6f-mp0-l1-p4__cuts-1080p60_8-r2');
  assert.equal(runName('v6f-mp0-l1-p4', 'cuts', '1080p60@8', 1, 1.1), 'v6f-mp0-l1-p4__cuts-1080p60_8-s110-r1');
});

test('variants: each configuration with each value of a setting, under an id that says it', () => {
  const v = variants([{ ...base, id: 'x' }], 'layers', [2]);
  assert.deepEqual(v.map((c) => [c.id, c.layers]), [['v6f-mp0-l2-p4', 2]]);
  assert.deepEqual(variants([{ ...base, id: 'x' }], 'keyScale', [1, 4]).map((c) => c.id), ['v6f-mp0-l3-p4-k1', 'v6f-mp0-l3-p4-k4']);
});
