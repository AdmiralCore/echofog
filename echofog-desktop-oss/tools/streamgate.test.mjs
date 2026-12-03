import { test } from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));

const THRESHOLDS = {
  quality: { clips: ['cuts'], scenarios: ['1080p60@12'], repeats: 3, spreadMax: 0.5, meanToSunshineMin: 0, meanToObsLLMin: -1, p5ToBestMin: -2 },
  stream: [
    { id: 'clean', cell: '^topo-1to3-1080p60-clean$', minMinutes: 10, freezesOver1sMax: 0, latencyP95MsMax: 60, idrPerMinMax: 7, hitchesPerMinMax: 6 },
    { id: 'loss2', cell: '^net-1to3-1080p60-loss2$', freezesPerMinMax: 1 },
    { id: 'rate0.8', cell: '^net-1to3-1080p60-rate0.8$', recoverySMax: 5 },
  ],
};

const json = (path, v) => {
  mkdirSync(dirname(path), { recursive: true });
  writeFileSync(path, JSON.stringify(v));
};

const T0 = 1_800_000_000_000;

/** One repeat of a cell, as the stream-load stand leaves it. */
function repeat(root, cell, { minutes = 10, freezes = [], latency = 20, hitches = 0, idr = 0, recovery = null, viewer = {} } = {}) {
  const dir = join(root, 'run1', cell, 'rep1');
  const end = T0 + 8000 + minutes * 60000;
  const off = T0 + 60000;
  const timeline = [];
  for (let s = off / 1000; s < off / 1000 + 60; s++) timeline.push([s, recovery != null && s - off / 1000 >= recovery ? 60 : 30]);
  json(join(dir, 'out', 's1.summary.json'), { node: 's1', role: 'streamer', started_ms: T0, ended_ms: end, trace_fps: 60, ...(idr ? { encoder_keyframe_requests: idr } : {}) });
  json(join(dir, 'out', 'v1.summary.json'), {
    node: 'v1', role: 'viewer', started_ms: T0, ended_ms: end,
    streams: [{ stream: 'screen_s1', first_frame_unix_ms: T0, latency_p95_ms: latency, intervals_over_2x: hitches, freeze_events: freezes.map(([at, ms]) => [T0 + at, ms]), timeline_frames_per_sec: timeline, ...viewer }],
  });
  json(join(dir, 'events.json'), recovery == null ? [] : [{ type: 'rate_off', t: off }]);
}

const GOOD = { ours: [90, 85], sunshine: [89, 85], 'obs-ll': [90.5, 86], 'obs-default': [92, 88] };

/** The inputs of one run of the gate; edit changes them before they are written. */
function run(edit = () => {}) {
  const root = mkdtempSync(join(tmpdir(), 'gate-'));
  try {
    const q = structuredClone(GOOD);
    const s = { clean: {}, loss2: {}, rate: { recovery: 2 } };
    const o = { q, s, repeats: {}, spread: 0, raw: {}, skip: [] };
    edit(o);
    for (const [side, v] of Object.entries(o.q)) {
      for (let k = 1; k <= (o.repeats[side] ?? 3); k++) {
        const name = side === 'ours' ? `cuts-1080p60_12-r${k}` : `cuts-1080p60_12-${side}-r${k}`;
        json(join(root, side === 'ours' ? 'ours' : 'ref', name + '.json'), o.raw[side] ?? { vmafMean: v[0] + (side === 'ours' && k === 2 ? o.spread : 0), vmafP5: v[1] });
      }
    }
    for (const d of ['ours', 'ref']) mkdirSync(join(root, d), { recursive: true });
    for (const [key, cell] of [['clean', 'topo-1to3-1080p60-clean'], ['loss2', 'net-1to3-1080p60-loss2'], ['rate', 'net-1to3-1080p60-rate0.8']]) {
      if (!o.skip.includes(key)) repeat(join(root, 'sl'), cell, o.s[key]);
    }
    json(join(root, 'thresholds.json'), THRESHOLDS);
    const r = spawnSync(process.execPath, [join(here, 'streamgate.mjs'), '--ours', join(root, 'ours'), '--ref', join(root, 'ref'), '--stream', join(root, 'sl', 'run1'), '--thresholds', join(root, 'thresholds.json')], { encoding: 'utf8' });
    return { code: r.status, out: r.stdout, err: r.stderr };
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
}

test('everything within the thresholds: the table and exit 0', () => {
  const r = run();
  assert.equal(r.code, 0, r.err);
  assert.match(r.out, /\| cuts \| 1080p60@12 \| 90\.00 \/ 85\.00 \| 89\.00 \/ 85\.00 \| 90\.50 \/ 86\.00 \|.*\| 1\.00 \| -0\.50 \| -1\.00 \|.*да \|/);
  assert.match(r.out, /net-1to3-1080p60-rate0\.8/);
});

const worse = [
  ['p5 under the better reference by more than 2', (o) => { o.q.ours[1] = 83.9; }, /cuts 1080p60@12: p5/],
  ['mean under Sunshine', (o) => { o.q.ours[0] = 88.9; o.q['obs-ll'][0] = 89; }, /cuts 1080p60@12: .*Sunshine/],
  ['mean under OBS low latency by more than 1', (o) => { o.q['obs-ll'][0] = 91.1; }, /cuts 1080p60@12: .*OBS/],
  ['repeats too far apart', (o) => { o.spread = 0.9; o.q.ours[0] = 90; }, /cuts 1080p60@12: .*разброс/],
  ['a freeze over 1 s in ten clean minutes', (o) => { o.s.clean.freezes = [[30000, 1200]]; }, /clean.*фриз/],
  ['latency p95', (o) => { o.s.clean.latency = 80; }, /clean.*задержка/],
  ['keyframe requests', (o) => { o.s.clean.idr = 101; }, /clean.*IDR/],
  ['uneven frames', (o) => { o.s.clean.hitches = 90; }, /clean.*ровность/],
  ['more than a freeze a minute under loss', (o) => { o.s.loss2.freezes = Array.from({ length: 12 }, (_, i) => [20000 + i * 5000, 300]); }, /loss2.*фриз/],
  ['slow return after the link', (o) => { o.s.rate.recovery = 8; }, /rate0\.8.*возврат/],
];
for (const [name, edit, message] of worse) {
  test('fails on a threshold: ' + name, () => {
    const r = run(edit);
    assert.equal(r.code, 1, r.out + r.err);
    assert.match(r.err, message);
  });
}

const absent = [
  ['a reference column', (o) => { delete o.q['obs-ll']; }, /cuts 1080p60@12: нет эталона obs-ll/],
  ['our column', (o) => { delete o.q.ours; }, /cuts 1080p60@12: нет наших/],
  ['a repeat', (o) => { o.repeats.sunshine = 2; }, /cuts 1080p60@12: .*sunshine.*2 из 3/],
  ['a field of a result', (o) => { o.raw.sunshine = { vmafMean: 89 }; }, /sunshine-r1\.json: .*vmafP5/],
  ['a stream cell', (o) => { o.skip = ['loss2']; }, /loss2: нет/],
  ['a run long enough', (o) => { o.s.clean.minutes = 3; }, /clean: нет.*10 мин/],
  ['a field of a viewer', (o) => { o.s.clean.viewer = { latency_p95_ms: undefined }; }, /v1\.summary\.json: .*latency_p95_ms/],
];
for (const [name, edit, message] of absent) {
  test('says what is missing and never writes 0: ' + name, () => {
    const r = run(edit);
    assert.equal(r.code, 2, r.out + r.err);
    assert.match(r.err, message);
    assert.doesNotMatch(r.out, /\| 0\.00 \/ 0\.00 \|/);
  });
}
