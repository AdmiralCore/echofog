#!/usr/bin/env node
// vmaf-compare (PIC-M-1): scores an encoder bench run against its reference clip and prints one table row.
//
//   node tools/vmaf-compare.mjs --ref clip.mkv --h264 run.h264 --csv run.csv --size 1920x1080 --fps 60 --kbps 12000 [--json out.json] [--model vmaf_v0.6.1]
//
// run.h264 and run.csv are what TestNvencQualityBench writes (internal/nativecap). ffmpeg with libvmaf must be on the
// path. The reference is scaled to the encoding size (bicubic, as the bench scaled it for the encoder); a raw .h264 has no
// time stamps, and a clip's own are rounded to milliseconds (not even at 144 fps), so both inputs are paired by frame
// number: pts N/fps. Model vmaf_v0.6.1, vmaf_4k_v0.6.1 from 2160 lines up.
import { spawnSync } from 'node:child_process';
import { readFileSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { parseFrameCSV, parseVmafLog, summarize } from './vmaf-lib.mjs';

function args(argv) {
  const a = {};
  for (let i = 0; i < argv.length; i += 2) a[argv[i].replace(/^--/, '')] = argv[i + 1];
  return a;
}

// The bench hands the encoder the clip's planes as they are, and the encoder tags its stream bt709 while a clip carries no
// colour tags: left like that, ffmpeg converts one side's matrix before libvmaf and the score measures that, not the
// encoder. Both sides are given one set of tags, which relabels and converts nothing.
const SAME_TAGS = 'setparams=range=tv:colorspace=bt709:color_primaries=bt709:color_trc=bt709';

/** The ffmpeg arguments that write the per-frame VMAF json to logName (relative to ffmpeg's cwd). */
export function ffmpegArgs({ ref, h264, w, h, fps, model, logName }) {
  const graph =
    `[0:v]${SAME_TAGS},format=yuv420p,setpts=N/(${fps}*TB)[d];` +
    `[1:v]${SAME_TAGS},scale=${w}:${h}:flags=bicubic,format=yuv420p,setpts=N/(${fps}*TB)[r];` +
    `[d][r]libvmaf=log_fmt=json:log_path=${logName}:n_threads=8:model=version=${model}`;
  return ['-v', 'error', '-framerate', String(fps), '-i', h264, '-i', ref, '-filter_complex', graph, '-f', 'null', '-'];
}

export function score({ ref, h264, csv, size, fps, kbps, model }) {
  const [w, h] = size.split('x').map(Number);
  const m = model || (h >= 2160 ? 'vmaf_4k_v0.6.1' : 'vmaf_v0.6.1');
  const dir = mkdtempSync(join(tmpdir(), 'vmaf-'));
  try {
    const r = spawnSync('ffmpeg', ffmpegArgs({ ref, h264, w, h, fps, model: m, logName: 'log.json' }), { cwd: dir, encoding: 'utf8' });
    if (r.status !== 0) throw new Error('ffmpeg failed: status ' + r.status + ' signal ' + r.signal + ' ' + (r.stderr || r.error));
    const vmaf = parseVmafLog(JSON.parse(readFileSync(join(dir, 'log.json'), 'utf8')));
    return { model: m, ...summarize({ vmaf, fps, rows: parseFrameCSV(readFileSync(csv, 'utf8')), kbps }) };
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

const f1 = (x) => (x == null ? '-' : x.toFixed(1));

export function tableRow(name, s) {
  return `| ${name} | ${f1(s.vmafMean)} | ${f1(s.vmafP5)} | ${f1(s.vmafMinSec)} | ${f1(s.qpMean)} | ${f1(s.qpP95)} | ${f1(s.idrMs)} | ${f1(s.tookP95)} | ${s.mbps.toFixed(2)} |`;
}
export const tableHeader =
  '| run | VMAF mean | VMAF p5 | VMAF min 1 s | QP mean | QP p95 | IDR, ms of bitrate | encode p95, ms | Mbit/s |\n|---|---|---|---|---|---|---|---|---|';

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const a = args(process.argv.slice(2));
  for (const k of ['ref', 'h264', 'csv', 'size', 'fps', 'kbps']) if (!a[k]) { console.error('missing --' + k); process.exit(2); }
  const s = score({ ref: a.ref, h264: a.h264, csv: a.csv, size: a.size, fps: +a.fps, kbps: +a.kbps, model: a.model });
  if (a.json) writeFileSync(a.json, JSON.stringify(s, null, 2));
  console.log(tableHeader + '\n' + tableRow(a.h264.split('/').pop().split(String.fromCharCode(92)).pop(), s));
}
