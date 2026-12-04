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

/** One repeat of a cell, as the stream-load stand leaves it: a streamer and three viewers; viewers[i] edits the i-th. */
function repeat(root, cell, { rep = 1, minutes = 10, freezes = [], latency = 20, hitches = 0, idr = 0, recovery = null, viewer = {}, viewers = [], lost = 0, silent = 0, noOut = false, invalid = false, streamer = {}, event = {} } = {}) {
  const dir = join(root, 'run1', cell, 'rep' + rep);
  const end = T0 + 8000 + minutes * 60000;
  const off = T0 + 60000;
  if (invalid) json(join(root, 'run1', 'results', `${cell}.rep${rep}.json`), { cell, rep, color: 'invalid' });
  if (noOut) {
    mkdirSync(dir, { recursive: true });
    return;
  }
  const timeline = [];
  for (let s = T0 / 1000; s < end / 1000 - silent; s++) {
    const slow = recovery != null && s >= off / 1000 && s - off / 1000 < recovery;
    timeline.push([s, slow ? 30 : 60]);
  }
  json(join(dir, 'out', 's1.summary.json'), { node: 's1', role: 'streamer', started_ms: T0, ended_ms: end, trace_fps: 60, ...(idr ? { encoder_keyframe_requests: idr } : {}), ...streamer });
  for (let i = 0; i < 3 - lost; i++) {
    const st = { stream: 'screen_s1', first_frame_unix_ms: T0, latency_p95_ms: latency, intervals_over_2x: hitches, freeze_events: freezes.map(([at, ms]) => [T0 + at, ms]), timeline_frames_per_sec: timeline, ...(i === 0 ? viewer : {}), ...viewers[i] };
    if (st.freeze_events_rel) st.freeze_events = st.freeze_events_rel.map(([at, ms]) => [T0 + at, ms]);
    json(join(dir, 'out', `v${i + 1}.summary.json`), { node: 'v' + (i + 1), role: 'viewer', started_ms: T0, ended_ms: end, streams: [st] });
  }
  json(join(dir, 'events.json'), recovery == null ? [] : [{ type: 'rate_off', t: off, ...event }]);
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
      if (o.skip.includes(key)) continue;
      [o.s[key]].flat().forEach((r, i) => repeat(join(root, 'sl'), cell, { rep: i + 1, ...r }));
    }
    const t = structuredClone(THRESHOLDS);
    o.thresholds?.(t);
    json(join(root, 'thresholds.json'), t);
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

// acceptance of 51e865ac: a value that is not a finite number, and a repeat without a result, are no data - never a pass
const noValue = [
  ['null in a reference', (o) => { o.raw.sunshine = { vmafMean: null, vmafP5: null }; }, /sunshine-r1\.json: .*vmafMean/],
  ['a text in our column', (o) => { o.raw.ours = { vmafMean: 'NaN', vmafP5: 85 }; }, /cuts-1080p60_12-r1\.json: .*vmafMean/],
  ['null in our column', (o) => { o.raw.ours = { vmafMean: null, vmafP5: null }; }, /cuts-1080p60_12-r1\.json: .*vmafMean/],
  ['the latency of a viewer', (o) => { o.s.clean.viewer = { latency_p95_ms: null }; }, /v1\.summary\.json: .*latency_p95_ms/],
  ['the uneven frames of a viewer', (o) => { o.s.clean.viewer = { intervals_over_2x: '0' }; }, /v1\.summary\.json: .*intervals_over_2x/],
  ['a freeze of a viewer', (o) => { o.s.clean.viewer = { freeze_events: [[T0 + 30000, null]] }; }, /v1\.summary\.json: .*freeze_events/],
  ['the freezes as a whole', (o) => { o.s.clean.viewer = { freeze_events: null }; }, /v1\.summary\.json: .*freeze_events/],
  ['the frames per second', (o) => { o.s.rate.viewer = { timeline_frames_per_sec: [[T0 / 1000, null]] }; }, /v1\.summary\.json: .*timeline_frames_per_sec/],
  ['the end of the streamer', (o) => { o.s.clean.streamer = { ended_ms: null }; }, /s1\.summary\.json: .*ended_ms/],
  ['the keyframe requests', (o) => { o.s.clean.streamer = { encoder_keyframe_requests: null }; }, /s1\.summary\.json: .*encoder_keyframe_requests/],
  ['the time the limit was lifted', (o) => { o.s.rate.event = { t: null }; }, /events\.json: .*rate_off/],
  ['a repeat that died in a long cell', (o) => { o.s.clean = [{}, { minutes: 3, freezes: [[150000, 30000]] }]; }, /clean.*rep2.*короче 10 мин/],
  ['a repeat that left no output', (o) => { o.s.loss2 = [{}, { noOut: true }]; }, /loss2.*rep2.*нет итога/],
  ['a repeat the stand called invalid', (o) => { o.s.loss2 = [{}, { invalid: true, freezes: Array.from({ length: 40 }, (_, i) => [20000 + i * 5000, 300]) }]; }, /loss2.*rep2.*invalid/],
  ['a viewer without a summary', (o) => { o.s.clean.lost = 1; }, /clean.*зрителей 2 из 3/],
  ['a stream that stopped and never came back', (o) => { o.s.clean.silent = 120; }, /v1\.summary\.json: .*кадры кончились/],
  ['a threshold that is not there', (o) => { delete o.thresholds; o.thresholds = (t) => { delete t.quality.meanToSunshineMin; }; }, /meanToSunshineMin/],
  ['a threshold with a wrong name', (o) => { o.thresholds = (t) => { t.stream[0].latencyP95Max = 60; }; }, /latencyP95Max/],
];
for (const [name, edit, message] of noValue) {
  test('no data is never a pass: ' + name, () => {
    const r = run(edit);
    assert.equal(r.code, 2, r.out + r.err);
    assert.match(r.err, message);
    assert.doesNotMatch(r.err, /-89\.00|-85\.00/);
  });
}

test('no data in one column: no verdict "yes" and no comparison for the line', () => {
  const r = run((o) => { o.raw.sunshine = { vmafMean: null, vmafP5: null }; });
  assert.match(r.out, /\| cuts \| 1080p60@12 \| 90\.00 \/ 85\.00 \| нет данных \|.*\| нет данных \| -0\.50 \| нет данных \| нет данных \|/);
});

test('the first seconds after the first frame are not judged', () => {
  const r = run((o) => { o.s.clean.freezes = [[3000, 2000]]; });
  assert.equal(r.code, 0, r.err);
});

const oneBad = [
  ['the freeze of one viewer of three', (o) => { o.s.clean.viewers = [{}, { freeze_events_rel: [[30000, 1500]] }]; }, /clean.*фриз/],
  ['the latency of one viewer of three', (o) => { o.s.clean.viewers = [{}, {}, { latency_p95_ms: 90 }]; }, /clean.*задержка/],
  ['one repeat of two', (o) => { o.s.clean = [{}, { latency: 90 }]; }, /clean.*задержка/],
];
for (const [name, edit, message] of oneBad) {
  test('the worst counts: ' + name, () => {
    const r = run(edit);
    assert.equal(r.code, 1, r.out + r.err);
    assert.match(r.err, message);
  });
}

test('worse and missing at once: code 2 and both are said', () => {
  const r = run((o) => { o.q.ours[1] = 80; o.skip = ['loss2']; });
  assert.equal(r.code, 2, r.err);
  assert.match(r.err, /cuts 1080p60@12: p5/);
  assert.match(r.err, /loss2: нет/);
});
