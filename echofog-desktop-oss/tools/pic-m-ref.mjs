#!/usr/bin/env node
// pic-m-ref (E30-REF-1): the reference columns beside the PIC-M table. Every clip and scenario is encoded by ffmpeg's
// h264_nvenc on the same card with the settings of Sunshine and OBS (pic-m-ref-lib) and scored as ours are. It takes the
// encoder: run it under tools/lock.sh heavy, one at a time, never in the owner's call.
//
//   node tools/pic-m-ref.mjs --clips D:/echofog-clips/real --ours D:/echofog-clips/results/real-idr10 --out D:/echofog-clips/results/ref [--repeats 3] [--only chat,cuts] [--scenario 1080p60@8] [--profile sunshine]
//   node tools/pic-m-ref.mjs --ours ... --out ... --table     (only rebuild <out>/table.md)
//
// Our own runs, the 1080p60@8 point among them, come from pic-m-sweep.mjs with ECHOFOG_ENC_BENCH_IDR=10s.
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { CLIPS, SCENARIOS, selectClips } from './pic-m-sweep.mjs';
import { score } from './vmaf-compare.mjs';
import { PROFILES, compareTable, packetsCSV, pictureStats, refArgs } from './pic-m-ref-lib.mjs';

const mean = (a) => a.reduce((x, y) => x + y, 0) / a.length;

/** The repeats <prefix>-r<k>.json of a directory as one: the means, and how far apart the mean VMAF of the repeats lie. */
function repeatsOf(dir, files, prefix) {
  const rs = files.filter((f) => f.startsWith(prefix + '-r') && f.endsWith('.json')).map((f) => JSON.parse(readFileSync(join(dir, f), 'utf8')));
  if (!rs.length) return undefined;
  const means = rs.map((r) => r.vmafMean);
  const pictureMbps = rs.every((r) => r.pictureMbps != null) ? mean(rs.map((r) => r.pictureMbps)) : undefined;
  return { vmafMean: mean(means), vmafP5: mean(rs.map((r) => r.vmafP5)), pictureMbps, spread: Math.max(...means) - Math.min(...means) };
}

/** The lines of compareTable: every clip and scenario that has a reference run, ours beside them. */
export function collectLines(oursDir, refDir) {
  const ours = readdirSync(oursDir);
  const refs = readdirSync(refDir);
  const lines = [];
  for (const clip of CLIPS) {
    for (const s of SCENARIOS) {
      const key = `${clip}-${s.name.replace('@', '_')}`;
      const line = { clip, scenario: s.name, ours: repeatsOf(oursDir, ours, key) };
      for (const p of Object.keys(PROFILES)) {
        const r = repeatsOf(refDir, refs, `${key}-${p}`);
        if (r) line[p] = r;
      }
      const sides = [line.ours, ...Object.keys(PROFILES).map((p) => line[p])].filter(Boolean);
      if (sides.length === (line.ours ? 1 : 0)) continue;
      line.spread = Math.max(...sides.map((x) => x.spread));
      lines.push(line);
    }
  }
  return lines;
}

function run(cmd, a, timeout = 600000) {
  const r = spawnSync(cmd, a, { encoding: 'utf8', timeout, maxBuffer: 1 << 26 });
  if (r.status !== 0) throw new Error(`${cmd} failed: status ${r.status} signal ${r.signal} ${r.stderr || r.error}`);
  return r.stdout;
}

if (process.argv[1] && fileURLToPath(import.meta.url) === resolve(process.argv[1])) {
  const arg = (name, def) => {
    const i = process.argv.indexOf('--' + name);
    return i > 0 ? process.argv[i + 1] : def;
  };
  const clips = resolve(arg('clips', 'D:/echofog-clips/real'));
  const ours = resolve(arg('ours', 'D:/echofog-clips/results/real-idr10'));
  const out = resolve(arg('out', 'D:/echofog-clips/results/ref'));
  const repeats = +arg('repeats', 3);
  const scn = arg('scenario', '');
  const only = arg('profile', '');
  mkdirSync(out, { recursive: true });
  if (!process.argv.includes('--table')) {
    for (const clip of selectClips(arg('only', ''))) {
      for (const s of SCENARIOS.filter((x) => !scn || x.name === scn)) {
        const ref = join(clips, `${clip}-${s.master}.mkv`);
        if (!existsSync(ref)) { console.log('no clip', ref, '- skipped'); continue; }
        for (const profile of Object.keys(PROFILES).filter((p) => !only || p === only)) {
          for (let k = 1; k <= repeats; k++) {
            const name = `${clip}-${s.name.replace('@', '_')}-${profile}-r${k}`;
            const h264 = join(out, name + '.h264');
            const csv = join(out, name + '.csv');
            run('ffmpeg', refArgs({ ref, size: s.size, fps: s.fps, kbps: s.kbps, out: h264, profile }));
            writeFileSync(csv, packetsCSV(run('ffprobe', ['-v', 'error', '-select_streams', 'v', '-show_entries', 'packet=size,flags', '-of', 'csv=p=0', h264])));
            const res = score({ ref, h264, csv, size: s.size, fps: s.fps, kbps: s.kbps });
            Object.assign(res, pictureStats(readFileSync(h264), res.frames, s.fps));
            writeFileSync(join(out, name + '.json'), JSON.stringify(res, null, 2));
            rmSync(h264);
            console.log(name, 'VMAF', res.vmafMean.toFixed(2), 'p5', res.vmafP5.toFixed(1), 'IDR', res.idrCount, res.mbps.toFixed(2), 'Mbit/s');
          }
        }
      }
    }
  }
  writeFileSync(join(out, 'table.md'), compareTable(collectLines(ours, out)));
  console.log(readFileSync(join(out, 'table.md'), 'utf8'));
}
