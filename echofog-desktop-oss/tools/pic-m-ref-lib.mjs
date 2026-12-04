// The references of pic-m-ref.mjs (E30-REF-1): what "on a par with the others" means, as numbers. The same card (h264_nvenc
// of ffmpeg), the same clips and bitrates, the settings the others publish. Their code was not read for this (GPL); the
// settings are those listed in the task.
const LOW_LATENCY = ['-bf', '0', '-rc-lookahead', '0', '-zerolatency', '1', '-delay', '0'];

export const PROFILES = {
  // Sunshine: P1, ultra low latency, a VBV buffer of one frame, a quarter-resolution first pass, no AQ
  sunshine: { buffer: (kbps, fps) => Math.round((kbps * 1000) / fps), flags: ['-preset', 'p1', '-tune', 'ull', '-spatial-aq', '0', ...LOW_LATENCY] },
  // OBS set for low latency: P5, ll, a buffer of 1 s, spatial AQ, no B frames and no lookahead
  'obs-ll': { buffer: (kbps) => kbps * 1000, flags: ['-preset', 'p5', '-tune', 'll', '-spatial-aq', '1', ...LOW_LATENCY] },
  // OBS as it comes: P5, hq, two B frames, lookahead, spatial AQ 8 and temporal AQ - the upper bound, not low latency
  'obs-default': { buffer: (kbps) => kbps * 1000, flags: ['-preset', 'p5', '-tune', 'hq', '-bf', '2', '-rc-lookahead', '20', '-spatial-aq', '1', '-aq-strength', '8', '-temporal-aq', '1'] },
};

/** The ffmpeg arguments that encode the clip as the reference would: scaled bicubic as our bench scales, a keyframe every 10 s, frames paced by number. */
export function refArgs({ ref, size, fps, kbps, out, profile }) {
  const p = PROFILES[profile];
  if (!p) throw new Error('unknown profile ' + profile);
  const [w, h] = size.split('x');
  return ['-v', 'error', '-y', '-r', String(fps), '-i', ref, '-vf', `scale=${w}:${h}:flags=bicubic,format=yuv420p`, '-an',
    '-c:v', 'h264_nvenc', '-profile:v', 'high', ...p.flags, '-rc', 'cbr', '-multipass', 'qres',
    '-b:v', `${kbps}k`, '-maxrate', `${kbps}k`, '-bufsize', String(p.buffer(kbps, fps)),
    '-g', String(10 * fps), '-forced-idr', '1', '-no-scenecut', '1', '-fps_mode', 'passthrough', '-f', 'h264', out];
}

const FILLER = 12; // NAL unit type: bytes a constant bitrate is padded with, no part of the picture

/** The filler of an Annex B H.264 stream (the units of type 12, start codes included) and the bitrate without it. */
export function pictureStats(buf, frames, fps) {
  const starts = [];
  for (let i = buf.indexOf(1, 2); i >= 0 && i + 1 < buf.length; i = buf.indexOf(1, i + 1)) {
    if (buf[i - 1] === 0 && buf[i - 2] === 0) starts.push({ at: i >= 3 && buf[i - 3] === 0 ? i - 3 : i - 2, type: buf[i + 1] & 31 });
  }
  const fillerBytes = starts.reduce((n, s, k) => (s.type === FILLER ? n + (starts[k + 1]?.at ?? buf.length) - s.at : n), 0);
  return { fillerBytes, pictureMbps: ((buf.length - fillerBytes) * 8 * fps) / frames / 1e6 };
}

/** The frame CSV of vmaf-lib from "ffprobe -show_entries packet=size,flags -of csv=p=0": no QP, layer or time. */
export function packetsCSV(text) {
  const lines = text.split(/\r?\n/).filter((l) => l.trim() !== '');
  if (!lines.length) throw new Error('ffprobe gave no packets');
  const rows = lines.map((l, i) => {
    const [size, flags] = l.split(',');
    return `${i},${+size},${flags.includes('K') ? 'I' : 'P'},0,0,0`;
  });
  return ['frame,bytes,type,layer,qp,took_ms', ...rows].join('\n') + '\n';
}

/**
 * On a par: our mean VMAF is not under Sunshine's nor under OBS low latency's minus 1, and our p5 is not more than 2 under
 * either of theirs. gap: ours minus theirs (p5: against the better of the two).
 */
export function parity(ours, sunshine, obsLL) {
  const gap = { sunshine: ours.vmafMean - sunshine.vmafMean, obsLL: ours.vmafMean - obsLL.vmafMean, p5: ours.vmafP5 - Math.max(sunshine.vmafP5, obsLL.vmafP5) };
  return { ok: gap.sunshine >= 0 && gap.obsLL >= -1 && gap.p5 >= -2, gap };
}

/** One line per clip and scenario: mean / p5 of each side, the widest spread of a mean between repeats, the gaps, the verdict. */
export function compareTable(lines) {
  const f = (x) => (x == null || Number.isNaN(x) ? '-' : x.toFixed(1));
  const both = (s) => (s ? `${f(s.vmafMean)} / ${f(s.vmafP5)}` : '-');
  const head = '| clip | scenario | ours mean / p5 | Sunshine | OBS low latency | OBS default | spread | to Sunshine | to OBS ll | p5 gap | to OBS default | on a par | picture Mbit/s ours / Sunshine / OBS ll / OBS default |\n|---|---|---|---|---|---|---|---|---|---|---|---|---|';
  const mbps = (s) => (s?.pictureMbps == null ? '-' : s.pictureMbps.toFixed(2));
  return head + '\n' + lines.map((l) => {
    const p = l.ours && l.sunshine && l['obs-ll'] ? parity(l.ours, l.sunshine, l['obs-ll']) : null;
    const top = l.ours && l['obs-default'] ? l.ours.vmafMean - l['obs-default'].vmafMean : null;
    return `| ${l.clip} | ${l.scenario} | ${both(l.ours)} | ${both(l.sunshine)} | ${both(l['obs-ll'])} | ${both(l['obs-default'])} | ${l.spread == null ? '-' : l.spread.toFixed(2)} | ${f(p?.gap.sunshine)} | ${f(p?.gap.obsLL)} | ${f(p?.gap.p5)} | ${f(top)} | ${p ? (p.ok ? 'да' : 'нет') : '-'} | ${[l.ours, l.sunshine, l['obs-ll'], l['obs-default']].map(mbps).join(' / ')} |`;
  }).join('\n') + '\n';
}
