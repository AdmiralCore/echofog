#!/usr/bin/env node
// pic-m-sweep (PIC-M-1): the "as it is now" table. Every clip x scenario x repeat is encoded by the stream's own NVENC
// path (TestNvencQualityBench, so run it under tools/lock.sh heavy, one at a time, never in the owner's call) and scored
// by vmaf-compare. Results go to <out>/<clip>-<scenario>-r<k>.json and the table to <out>/table.md.
//
//   node tools/pic-m-sweep.mjs --clips D:/echofog-clips --out D:/echofog-clips/results/as-is [--repeats 3] [--only desk,dark]
//   node tools/pic-m-sweep.mjs --clips D:/echofog-clips/real --out D:/echofog-clips/results/real --only game3d,chat,video,cuts,dark
//
// The clip files are <clip>-2160p60.mkv and <clip>-1440p144.mkv (see D:/echofog-clips/gen-clips.sh). The matrix of the
// encoder (preset, AQ, buffer, layers, IDR) comes from the environment, as TestNvencQualityBench reads it; with nothing
// set it is what the stream runs now except the layers, which follow the stream's rule (3 from 48 fps) here.
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { score } from './vmaf-compare.mjs';
import { parseFrameCSV } from './vmaf-lib.mjs';
import { pictureStats } from './pic-m-ref-lib.mjs';

export const SCENARIOS = [
  { name: '1080p60@8', size: '1920x1080', fps: 60, kbps: 8000, master: '2160p60' },
  { name: '1080p60@12', size: '1920x1080', fps: 60, kbps: 12000, master: '2160p60' },
  { name: '1440p60@20', size: '2560x1440', fps: 60, kbps: 20000, master: '2160p60' },
  { name: '1440p144@38', size: '2560x1440', fps: 144, kbps: 38000, master: '1440p144' },
  { name: '2160p60@35', size: '3840x2160', fps: 60, kbps: 35000, master: '2160p60' },
];
export const CLIPS = ['desk', 'game', 'game3d', 'chat', 'video', 'cuts', 'dark'];

/** The clips --only names (a comma list; empty: all), in the order of CLIPS. */
export function selectClips(only) {
  if (!only) return CLIPS;
  const want = only.split(',');
  const unknown = want.find((c) => !CLIPS.includes(c));
  if (unknown) throw new Error('unknown clip ' + unknown);
  return CLIPS.filter((c) => want.includes(c));
}

const arg = (name, def) => {
  const i = process.argv.indexOf('--' + name);
  return i > 0 ? process.argv[i + 1] : def;
};

/** Every <clip>-<scenario>-r<k>.json in dir, grouped by clip and scenario in the order of CLIPS and SCENARIOS, so runs of one clip at a time make one table. */
export function collect(dir) {
  const files = readdirSync(dir);
  const results = {};
  for (const clip of CLIPS) {
    for (const s of SCENARIOS) {
      const rs = files
        .filter((f) => f.startsWith(`${clip}-${s.name.replace('@', '_')}-r`) && f.endsWith('.json'))
        .sort()
        .map((f) => JSON.parse(readFileSync(join(dir, f), 'utf8')));
      if (rs.length) results[`${clip}|${s.name}`] = rs;
    }
  }
  return results;
}

/** The table: one line per clip and scenario with the mean of the repeats and the spread of the mean VMAF between them. */
export function tableMarkdown(results) {
  const head =
    '| clip | scenario | VMAF mean | spread of mean | VMAF p5 | VMAF min 1 s | QP mean | QP p95 | IDR, ms | encode p95, ms | Mbit/s |\n' +
    '|---|---|---|---|---|---|---|---|---|---|---|';
  const avg = (rs, k) => (rs.some((r) => r[k] == null) ? null : rs.reduce((s, r) => s + r[k], 0) / rs.length);
  const f = (x, d = 1) => (x == null ? '-' : x.toFixed(d));
  const lines = [];
  for (const key of Object.keys(results)) {
    const rs = results[key];
    const [clip, scn] = key.split('|');
    const means = rs.map((r) => r.vmafMean);
    lines.push(
      `| ${clip} | ${scn} | ${f(avg(rs, 'vmafMean'), 2)} | ${f(Math.max(...means) - Math.min(...means), 2)} | ${f(avg(rs, 'vmafP5'))} | ${f(avg(rs, 'vmafMinSec'))} | ${f(avg(rs, 'qpMean'))} | ${f(avg(rs, 'qpP95'))} | ${f(avg(rs, 'idrMs'), 0)} | ${f(avg(rs, 'tookP95'))} | ${f(avg(rs, 'mbps'), 2)} |`,
    );
  }
  return head + '\n' + lines.join('\n') + '\n';
}

if (process.argv[1] && fileURLToPath(import.meta.url) === resolve(process.argv[1])) {
  const clips = resolve(arg('clips', 'D:/echofog-clips'));
  const out = resolve(arg('out', join(clips, 'results', 'as-is')));
  const repeats = +arg('repeats', 3);
  const only = arg('only', '');
  const scn = arg('scenario', '');
  const pkg = resolve(dirname(fileURLToPath(import.meta.url)), '..');
  mkdirSync(out, { recursive: true });
  const exe = join(out, 'nativecap.test.exe');
  const b = spawnSync('go', ['test', '-c', '-o', exe, './internal/nativecap/'], { cwd: pkg, env: { ...process.env, GOWORK: 'off' }, encoding: 'utf8' });
  if (b.status !== 0) { console.error(b.stderr); process.exit(1); }
  const results = {};
  for (const clip of selectClips(only)) {
    for (const s of SCENARIOS.filter((x) => !scn || x.name === scn)) {
      const ref = join(clips, `${clip}-${s.master}.mkv`);
      if (!existsSync(ref)) { console.error('missing', ref); process.exit(1); }
      const key = `${clip}|${s.name}`;
      results[key] = [];
      for (let k = 1; k <= repeats; k++) {
        const name = `${clip}-${s.name.replace('@', '_')}-r${k}`;
        const env = {
          ...process.env,
          ECHOFOG_ENC_BENCH: ref, ECHOFOG_ENC_BENCH_OUT: out, ECHOFOG_ENC_BENCH_NAME: name,
          ECHOFOG_ENC_BENCH_SIZE: s.size, ECHOFOG_ENC_BENCH_FPS: String(s.fps), ECHOFOG_ENC_BENCH_KBPS: String(s.kbps),
        };
        env.ECHOFOG_ENC_BENCH_LAYERS ||= s.fps >= 48 ? '3' : s.fps >= 20 ? '2' : '1';
        let res;
        for (let attempt = 1; ; attempt++) {
          const r = spawnSync(exe, ['-test.run', '^TestNvencQualityBench$', '-test.v', '-test.count=1'], { cwd: join(pkg, 'internal', 'nativecap'), env, encoding: 'utf8', timeout: 180000 });
          if (r.status !== 0) { console.error(name, 'encoder run failed:', r.stdout, r.stderr); process.exit(1); }
          const rows = parseFrameCSV(readFileSync(join(out, name + '.csv'), 'utf8'));
          const empty = rows.filter((x) => x.bytes === 0).map((x) => x.frame);
          if (empty.length === 0) {
            res = score({ ref, h264: join(out, name + '.h264'), csv: join(out, name + '.csv'), size: s.size, fps: s.fps, kbps: s.kbps });
            res.attempts = attempt;
            break;
          }
          // the encoder gave an empty frame: the run is not scored (its pairing would be off by one) and is kept for the report
          console.log(name, 'attempt', attempt, 'empty frames', empty.join(','));
          writeFileSync(join(out, name + '.empty-' + attempt + '.txt'), empty.join(',') + String.fromCharCode(10));
          if (attempt >= 4) { console.error(name, 'empty frames in 4 runs'); process.exit(1); }
        }
        Object.assign(res, pictureStats(readFileSync(join(out, name + '.h264')), res.frames, s.fps));
        writeFileSync(join(out, name + '.json'), JSON.stringify(res, null, 2));
        results[key].push(res);
        console.log(name, 'VMAF', res.vmafMean.toFixed(2), 'p5', res.vmafP5.toFixed(1), 'min1s', res.vmafMinSec.toFixed(1), 'QP', res.qpMean?.toFixed(1), res.mbps.toFixed(2), 'Mbit/s');
      }
    }
  }
  writeFileSync(join(out, 'table.md'), tableMarkdown(collect(out)));
  console.log(readFileSync(join(out, 'table.md'), 'utf8'));
}
