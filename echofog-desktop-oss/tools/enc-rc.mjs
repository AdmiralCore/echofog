#!/usr/bin/env node
// enc-rc (E30-ENC-RC-1): the rate control matrix. Every configuration of enc-rc-lib on every cell: the quality bench of
// the stream's NVENC path scored by vmaf-compare, then a paced timing run from memory. It takes the encoder: run it under
// tools/lock.sh heavy, never in the owner's call. Runs already in <out> are skipped; --max-minutes ends a batch (exit 3
// while runs are left).
//
//   node tools/enc-rc.mjs --clips D:/echofog-clips/real --out D:/echofog-clips/enc-rc/runs [--ids id,id] [--repeat 1] [--layers 2] [--keyscale 1,4] [--scale 1.1] [--max-minutes 33]
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { SCENARIOS } from './pic-m-sweep.mjs';
import { score } from './vmaf-compare.mjs';
import { parseFrameCSV } from './vmaf-lib.mjs';
import { pictureStats } from './pic-m-ref-lib.mjs';
import { CELLS, TODAY, benchEnv, matrix, ordered, parseTiming, runName, summaryRow, variants } from './enc-rc-lib.mjs';

const arg = (name, def) => {
  const i = process.argv.indexOf('--' + name);
  return i > 0 ? process.argv[i + 1] : def;
};
const clips = resolve(arg('clips', 'D:/echofog-clips/real'));
const out = resolve(arg('out', 'D:/echofog-clips/enc-rc/runs'));
const repeat = +arg('repeat', 1);
const minutes = +arg('max-minutes', 33);
const ids = arg('ids', '');
const scales = arg('keyscale', '');
const layers = arg('layers', '');
const scale = +arg('scale', 1);
const pkg = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const cwd = join(pkg, 'internal', 'nativecap');

mkdirSync(out, { recursive: true });
const exe = join(out, 'nativecap.test.exe');
const b = spawnSync('go', ['test', '-c', '-o', exe, './internal/nativecap/'], { cwd: pkg, env: { ...process.env, GOWORK: 'off' }, encoding: 'utf8' });
if (b.status !== 0) { console.error(b.stderr); process.exit(1); }

let configs = matrix();
if (ids) configs = ids.split(',').map((id) => configs.find((c) => c.id === id) ?? (() => { throw new Error('unknown id ' + id); })());
if (layers) configs = variants(configs, 'layers', layers.split(',').map(Number));
if (scales) configs = variants(configs, 'keyScale', scales.split(',').map(Number));
configs = ordered(configs);

const bench = (test, env) => spawnSync(exe, ['-test.run', `^${test}$`, '-test.v', '-test.count=1'], { cwd, env, encoding: 'utf8', timeout: 180000 });
const start = Date.now();
let failed = 0;
for (const c of configs) {
  for (const cell of CELLS) {
    const s = SCENARIOS.find((x) => x.name === cell.scenario);
    const name = runName(c.id, cell.clip, s.name, repeat, scale);
    const kbps = Math.round(s.kbps * scale);
    const result = join(out, name + '.json');
    if (existsSync(result)) continue;
    if (Date.now() - start > minutes * 60000) { console.log('batch over'); process.exit(3); }
    const ref = join(clips, `${cell.clip}-${s.master}.mkv`);
    const env = { ...process.env, ...benchEnv(c), ECHOFOG_ENC_BENCH_SIZE: s.size, ECHOFOG_ENC_BENCH_FPS: String(s.fps), ECHOFOG_ENC_BENCH_KBPS: String(kbps) };
    let res = null;
    let why = '';
    for (let attempt = 1; attempt <= 3 && !res; attempt++) {
      // quality: unpaced, the rate control works on the frame rate it is told, not on the clock
      const r = bench('TestNvencQualityBench', { ...env, ECHOFOG_ENC_BENCH: ref, ECHOFOG_ENC_BENCH_OUT: out, ECHOFOG_ENC_BENCH_NAME: name, ECHOFOG_ENC_BENCH_PACE: '0' });
      if (r.status !== 0) { why = 'quality: ' + (r.stdout + r.stderr).slice(-600); continue; }
      const rows = parseFrameCSV(readFileSync(join(out, name + '.csv'), 'utf8'));
      const empty = rows.filter((x) => x.bytes === 0).length;
      if (empty) { why = `quality: ${empty} empty frames`; continue; }
      res = score({ ref, h264: join(out, name + '.h264'), csv: join(out, name + '.csv'), size: s.size, fps: s.fps, kbps });
      Object.assign(res, summaryRow(rows, kbps, s.fps), pictureStats(readFileSync(join(out, name + '.h264')), res.frames, s.fps), { attempts: attempt, kbps, fps: s.fps, scale });
    }
    let timing = null;
    for (let attempt = 1; attempt <= 3 && res && !timing; attempt++) {
      const r = bench('TestNvencTiming', { ...env, ECHOFOG_ENC_TIMING: ref, ECHOFOG_ENC_TIMING_LOAD: '32', ECHOFOG_ENC_TIMING_PACE: '1', ECHOFOG_ENC_TIMING_FRAMES: String(5 * s.fps) });
      timing = r.status === 0 ? parseTiming(r.stdout) : null;
      if (!timing) why = 'timing: ' + (r.stdout + r.stderr).slice(-600);
    }
    if (!res || !timing) { console.log(name, 'FAILED', why); writeFileSync(join(out, name + '.fail.txt'), why); failed++; if (failed >= 5) process.exit(1); continue; }
    Object.assign(res, timing);
    writeFileSync(result, JSON.stringify(res, null, 2));
    if (!(c.id === TODAY)) rmSync(join(out, name + '.h264'));
    console.log(name, 'VMAF', res.vmafMean.toFixed(2), 'p5', res.vmafP5.toFixed(1), res.pictureMbps.toFixed(2), 'Mbit/s picture, p99', res.p99Periods.toFixed(2), 'lat95', res.latP95);
  }
}
process.exit(failed ? 1 : 0);
