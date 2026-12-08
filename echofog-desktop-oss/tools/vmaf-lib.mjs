// The arithmetic of vmaf-compare.mjs (PIC-M-1): per-frame VMAF and the encoder's per-frame CSV into the figures of a table row.

/** Nearest-rank percentile of a copy of the list (p in 0..100); NaN for an empty list. */
export function percentile(list, p) {
  if (!list.length) return NaN;
  const s = list.slice().sort((a, b) => a - b);
  return s[Math.min(s.length - 1, Math.floor((p / 100) * s.length))];
}

/** The per-frame VMAF scores of a libvmaf json log, in frame order. */
export function parseVmafLog(log) {
  if (!log || !Array.isArray(log.frames)) throw new Error('not a libvmaf json log: no frames');
  return log.frames.map((f) => f.metrics.vmaf);
}

/** The mean of each full second of fps frames; the partial tail is dropped. */
export function secondMeans(values, fps) {
  const out = [];
  for (let i = 0; i + fps <= values.length; i += fps) {
    let sum = 0;
    for (let j = i; j < i + fps; j++) sum += values[j];
    out.push(sum / fps);
  }
  return out;
}

/** The rows of the encoder bench CSV (TestNvencQualityBench). */
export function parseFrameCSV(text) {
  const lines = text.split(/\r?\n/).filter((l) => l.trim() !== '');
  if (!lines.length || lines[0].trim() !== 'frame,bytes,type,layer,qp,took_ms') throw new Error('unexpected CSV header: ' + (lines[0] || ''));
  return lines.slice(1).map((l) => {
    const [frame, bytes, type, layer, qp, tookMs] = l.split(',');
    return { frame: +frame, bytes: +bytes, type, layer: +layer, qp: +qp, tookMs: +tookMs };
  });
}

const mean = (a) => a.reduce((x, y) => x + y, 0) / a.length;

/**
 * One table row. vmaf: a score per frame; rows: the CSV rows of the same frames; kbps: the bitrate the encoder was set to.
 * vmafP5 is the 5th percentile of the frames, vmafMinSec the lowest mean of a full second, idrMs the mean keyframe
 * in milliseconds of the bitrate. emptyFrames: frames the encoder gave with no bytes; they shift the pairing by one frame
 * and the run must be thrown away. QP columns are null when the encoder reported none.
 */
export function summarize({ vmaf, fps, rows, kbps }) {
  if (vmaf.length !== rows.length) throw new Error(`frames differ: ${vmaf.length} scored, ${rows.length} in the CSV`);
  const qps = rows.map((r) => r.qp).filter((q) => q > 0);
  const idr = rows.filter((r) => r.type === 'I');
  const bytes = rows.reduce((s, r) => s + r.bytes, 0);
  const secs = secondMeans(vmaf, fps);
  return {
    frames: rows.length,
    emptyFrames: rows.filter((r) => r.bytes === 0).length,
    vmafMean: mean(vmaf),
    vmafP5: percentile(vmaf, 5),
    vmafMinSec: secs.length ? Math.min(...secs) : null,
    qpMean: qps.length ? mean(qps) : null,
    qpP95: qps.length ? percentile(qps, 95) : null,
    idrCount: idr.length,
    idrMs: idr.length ? mean(idr.map((r) => (r.bytes * 8) / (kbps * 1000) * 1000)) : null,
    tookP95: percentile(rows.map((r) => r.tookMs), 95),
    mbps: (bytes * 8) / (rows.length / fps) / 1e6,
  };
}
