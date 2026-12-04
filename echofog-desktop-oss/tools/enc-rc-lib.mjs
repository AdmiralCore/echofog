// The matrix of enc-rc.mjs (E30-ENC-RC-1) and the rule that picks the settings of the stream's rate control out of it.

/** Where the stream was behind the references (E30-REF-1). */
export const CELLS = ['game3d', 'cuts'].flatMap((clip) => ['1080p60@8', '1440p60@20'].map((scenario) => ({ clip, scenario })));

const PACING = 2.5; // the pacer of the stream sends at this multiple of the bitrate (nativecap/rtp.go)
const BITRATE_SLACK = 1.05; // "at the same bitrate": more than this over the target is bought with bits
const P99_PERIODS = 2;

export const configId = (c) => `v${c.vbv}-mp${c.multipass}-l${c.layers}-${c.preset}${c.keyScale ? '-k' + c.keyScale : ''}`;

/** Every rate buffer (1, 2, 6 frames, 200 ms) x second pass (off, quarter, full) x temporal layers x preset. */
export function matrix() {
  const out = [];
  for (const preset of ['p3', 'p4', 'p5'])
    for (const layers of [1, 3])
      for (const multipass of [0, 1, 2])
        for (const vbv of ['1f', '2f', '6f', '200']) {
          const c = { vbv, multipass, layers, preset };
          out.push({ ...c, id: configId(c) });
        }
  return out;
}

/** The stream as it is: 100 ms (6 frames at 60 fps), no second pass, 3 layers, P4. */
export const TODAY = configId({ vbv: '6f', multipass: 0, layers: 3, preset: 'p4' });

/** Each configuration with each of the values of one setting (a value the matrix does not hold). */
export const variants = (configs, key, values) => configs.flatMap((c) => values.map((v) => ({ ...c, [key]: v, id: configId({ ...c, [key]: v }) })));

/** The environment of the Go benches for a configuration. */
export const benchEnv = (c) => ({
  ECHOFOG_ENC_BENCH_BUFFER: c.vbv,
  ECHOFOG_ENC_BENCH_MULTIPASS: String(c.multipass),
  ECHOFOG_ENC_BENCH_LAYERS: String(c.layers),
  ECHOFOG_ENC_BENCH_KEYSCALE: c.keyScale ? String(c.keyScale) : '',
  ECHOFOG_ENC_BENCH_IDR: '10s',
  ECHOFOG_NV_PRESET: c.preset,
});

/** How many frame periods the pacer takes to send a frame of this many bytes. */
export const pacerPeriods = (bytes, kbps, fps) => (bytes * 8 * fps) / (PACING * kbps * 1000);

/** The frame sizes of a run in pacer periods: p99 and the largest, the first frame (the opening keyframe) left out. */
export function summaryRow(rows, kbps, fps) {
  const sizes = rows.slice(1).map((r) => r.bytes).sort((a, b) => a - b);
  const at = (i) => pacerPeriods(sizes[Math.min(i, sizes.length - 1)], kbps, fps);
  return { p99Periods: at(Math.floor(sizes.length * 0.99)), maxPeriods: at(sizes.length - 1) };
}

/** What rules a configuration out, in one cell. */
function fault(c) {
  if ((c.pictureMbps ?? c.mbps) * 1000 > c.kbps * BITRATE_SLACK) return 'bitrate';
  if (c.latP95 != null && c.latP95 > 1000 / c.fps) return 'latency';
  if (c.p99Periods > P99_PERIODS) return 'frame size';
  return null;
}

/**
 * runs: id -> its cells, all ids with the same cells in the same order. Every configuration with its gain in p5 over
 * `today` (mean of the cells, and the worst cell); those that stay within the bitrate, the time and the frame size first.
 */
export function rank(runs, today = TODAY) {
  const base = runs[today];
  return Object.entries(runs)
    .map(([id, cells]) => {
      const d = cells.map((c, i) => c.vmafP5 - base[i].vmafP5);
      const why = cells.map(fault).find(Boolean) ?? null;
      return { id, gain: d.reduce((a, b) => a + b, 0) / d.length, worst: Math.min(...d), ok: !why, why };
    })
    .sort((a, b) => b.ok - a.ok || b.gain - a.gain || a.id.localeCompare(b.id));
}

/** The numbers of a TestNvencTiming log line, null if there is none. */
export function parseTiming(log) {
  const m = log.match(/TIMING .*?out ([\d.]+) fps, latency p50 ([\d.]+) p95 ([\d.]+) max ([\d.]+) ms.*?found full (\d+)/);
  return m ? { outFps: +m[1], latP50: +m[2], latP95: +m[3], latMax: +m[4], blocked: +m[5] } : null;
}

const VBV_ORDER = ['6f', '1f', '2f', '200'];

/** The order of the runs: P4 without a second pass first, each rate buffer with 3 layers and then 1; the stream of today at the head. */
export function ordered(configs) {
  const key = (c) => [c.preset === 'p4' ? 0 : 1, c.multipass, VBV_ORDER.indexOf(c.vbv), c.preset, -c.layers];
  return [...configs].sort((a, b) => {
    const x = key(a);
    const y = key(b);
    const i = x.findIndex((v, k) => v !== y[k]);
    return i < 0 ? 0 : x[i] < y[i] ? -1 : 1;
  });
}

/** The name of a run; scale is the bitrate asked for over the scenario's. */
export const runName = (id, clip, scenario, repeat, scale) => `${id}__${clip}-${scenario.replace('@', '_')}${scale === 1 ? '' : '-s' + Math.round(scale * 100)}-r${repeat}`;

/**
 * The p5 at `mbps` of picture, on the line through the two runs of a configuration furthest apart in bitrate (p5 against
 * the logarithm of the bitrate); per10 is what 10 % more bitrate buys on that line. null without two bitrates.
 */
export function p5At(points, mbps) {
  const s = [...points].sort((a, b) => a.pictureMbps - b.pictureMbps);
  const lo = s[0];
  const hi = s[s.length - 1];
  if (!hi || hi.pictureMbps <= lo.pictureMbps) return null;
  const slope = (hi.vmafP5 - lo.vmafP5) / Math.log(hi.pictureMbps / lo.pictureMbps);
  const eps = 1e-9;
  return { p5: lo.vmafP5 + slope * Math.log(mbps / lo.pictureMbps), per10: slope * Math.log(1.1), extrapolated: mbps < lo.pictureMbps - eps || mbps > hi.pictureMbps + eps };
}
