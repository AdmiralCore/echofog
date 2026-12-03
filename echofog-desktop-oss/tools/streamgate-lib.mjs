// streamgate (E30-GATE-1): our stream against the references, from result files that already exist. Nothing is encoded or
// measured here. A value that is not there is reported as missing; it is never taken for 0.
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import { basename, dirname, join } from 'node:path';

const WARM_MS = 8000; // as the judge of the stream-load stand: the first seconds after the first frame do not count
const NONE = 'нет данных';
const PROFILES = ['sunshine', 'obs-ll', 'obs-default']; // obs-default is the upper bound: shown, not judged

const mean = (a) => a.reduce((x, y) => x + y, 0) / a.length;

/** The json of a result file; every field of need must be in it. */
function read(path, need = []) {
  let v;
  try {
    v = JSON.parse(readFileSync(path, 'utf8'));
  } catch (e) {
    throw new Error(`${path}: не читается: ${e.message}`);
  }
  const lost = need.filter((k) => v[k] === undefined);
  if (lost.length) throw new Error(`${path}: нет поля ${lost.join(', ')}`);
  return v;
}

const list = (dir) => {
  if (!dir || !existsSync(dir)) throw new Error('нет каталога ' + dir);
  return readdirSync(dir);
};

/** One side of one clip and scenario: the means over the repeats <prefix>-r<k>.json, or undefined with none. */
function side(dir, files, prefix) {
  const rs = files
    .filter((f) => f.startsWith(prefix + '-r') && /^\d+\.json$/.test(f.slice(prefix.length + 2)))
    .map((f) => read(join(dir, f), ['vmafMean', 'vmafP5']));
  if (!rs.length) return undefined;
  const means = rs.map((r) => r.vmafMean);
  return { n: rs.length, mean: mean(means), p5: mean(rs.map((r) => r.vmafP5)), spread: Math.max(...means) - Math.min(...means) };
}

const f2 = (x) => (x == null ? NONE : x.toFixed(2));
const pair = (s) => (s ? `${f2(s.mean)} / ${f2(s.p5)}` : NONE);

function quality(oursDir, refDir, t, failures, missing) {
  const ours = list(oursDir);
  const refs = list(refDir);
  const rows = [
    '| клип | пресет | наш VMAF ср / p5 | Sunshine | OBS без задержки | OBS по умолчанию | разброс | к Sunshine | к OBS ll | разрыв p5 | на равных |',
    '|---|---|---|---|---|---|---|---|---|---|---|',
  ];
  for (const clip of t.clips) {
    for (const scenario of t.scenarios) {
      const at = `${clip} ${scenario}`;
      const key = `${clip}-${scenario.replace('@', '_')}`;
      const o = side(oursDir, ours, key);
      const r = Object.fromEntries(PROFILES.map((p) => [p, side(refDir, refs, `${key}-${p}`)]));
      let whole = true;
      for (const [name, s, absent] of [['наши', o, 'нет наших прогонов'], ...['sunshine', 'obs-ll'].map((p) => [p, r[p], 'нет эталона ' + p])]) {
        if (!s) missing.push(`${at}: ${absent}`);
        else if (s.n < t.repeats) missing.push(`${at}: повторов ${name} ${s.n} из ${t.repeats}`);
        whole &&= !!s && s.n >= t.repeats;
      }
      const sun = r.sunshine;
      const ll = r['obs-ll'];
      const gapSun = o && sun ? o.mean - sun.mean : null;
      const gapLL = o && ll ? o.mean - ll.mean : null;
      const gapP5 = o && sun && ll ? o.p5 - Math.max(sun.p5, ll.p5) : null;
      const present = [o, ...Object.values(r)].filter(Boolean);
      const spread = present.length ? Math.max(...present.map((s) => s.spread)) : null;
      const bad = [];
      if (gapSun != null && gapSun < t.meanToSunshineMin) bad.push(`средний VMAF к Sunshine ${gapSun.toFixed(2)} (порог ${t.meanToSunshineMin})`);
      if (gapLL != null && gapLL < t.meanToObsLLMin) bad.push(`средний VMAF к OBS без задержки ${gapLL.toFixed(2)} (порог ${t.meanToObsLLMin})`);
      if (gapP5 != null && gapP5 < t.p5ToBestMin) bad.push(`p5 к лучшему эталону ${gapP5.toFixed(2)} (порог ${t.p5ToBestMin})`);
      if (spread != null && spread > t.spreadMax) bad.push(`разброс повторов ${spread.toFixed(2)} (порог ${t.spreadMax})`);
      failures.push(...bad.map((b) => `${at}: ${b}`));
      const verdict = bad.length ? 'нет' : whole ? 'да' : NONE;
      rows.push(`| ${clip} | ${scenario} | ${pair(o)} | ${pair(sun)} | ${pair(ll)} | ${pair(r['obs-default'])} | ${f2(spread)} | ${f2(gapSun)} | ${f2(gapLL)} | ${f2(gapP5)} | ${verdict} |`);
    }
  }
  return rows.join('\n') + '\n';
}

/** Every repeat <cell>/rep<N> with an out directory under the run directories, without those the stand called invalid. */
function repeats(runDirs) {
  const found = [];
  const walk = (dir, depth) => {
    if (/^rep\d+$/.test(basename(dir)) && existsSync(join(dir, 'out'))) {
      found.push({ dir, cell: basename(dirname(dir)), rep: +basename(dir).slice(3), run: dirname(dirname(dir)) });
      return;
    }
    if (depth === 0) return;
    for (const f of readdirSync(dir)) {
      const p = join(dir, f);
      if (statSync(p).isDirectory()) walk(p, depth - 1);
    }
  };
  for (const d of runDirs) {
    list(d);
    walk(d, 3);
  }
  return found.filter((r) => !invalid(r));
}

function invalid({ run, cell, rep }) {
  const one = join(run, 'results', `${cell}.rep${rep}.json`);
  return existsSync(one) && read(one).color === 'invalid';
}

/** What one repeat says: the worst of its viewers, and the streamer's keyframe requests. */
function measure({ dir }) {
  const out = join(dir, 'out');
  const sums = readdirSync(out).filter((f) => f.endsWith('.summary.json')).map((f) => ({ path: join(out, f), s: read(join(out, f), ['role', 'started_ms', 'ended_ms']) }));
  const streamer = sums.find((x) => x.s.role === 'streamer');
  const viewers = sums.filter((x) => x.s.role === 'viewer');
  if (!streamer || !viewers.length) throw new Error(`${out}: нет сводки стримера или зрителя`);
  const fps = read(streamer.path, ['trace_fps']).trace_fps;
  const events = read(join(dir, 'events.json'));
  const off = events.find((e) => e.type === 'rate_off');
  // the stand leaves the field out when there was no request (omitempty)
  const idr = streamer.s.encoder_keyframe_requests ?? 0;
  const m = { minutes: Infinity, freezesOver1s: 0, freezesPerMin: 0, latencyP95Ms: 0, hitchesPerMin: 0, recoveryS: off ? 0 : null };
  m.idrPerMin = idr / ((streamer.s.ended_ms - streamer.s.started_ms) / 60000);
  for (const v of viewers) {
    if (!v.s.streams?.length) throw new Error(`${v.path}: зритель не получил ни одного кадра`);
    for (const st of v.s.streams) {
      const lost = ['first_frame_unix_ms', 'latency_p95_ms', 'intervals_over_2x', 'freeze_events', 'timeline_frames_per_sec'].filter((k) => st[k] === undefined);
      if (lost.length) throw new Error(`${v.path}: нет поля ${lost.join(', ')}`);
      const warm = st.first_frame_unix_ms + WARM_MS;
      const span = Math.max((v.s.ended_ms - warm) / 60000, 0.1);
      const freezes = (st.freeze_events ?? []).filter((e) => e[0] >= warm);
      m.minutes = Math.min(m.minutes, span);
      m.freezesOver1s += freezes.filter((e) => e[1] > 1000).length;
      m.freezesPerMin = Math.max(m.freezesPerMin, freezes.length / span);
      m.latencyP95Ms = Math.max(m.latencyP95Ms, st.latency_p95_ms);
      // the stand counts these over the whole stream, the first seconds included
      m.hitchesPerMin = Math.max(m.hitchesPerMin, st.intervals_over_2x / span);
      if (off) {
        // seconds from the release of the link until a second with 95 % of the frames, as the judge counts them
        const frames = new Map(st.timeline_frames_per_sec);
        let back = Infinity;
        for (let s = Math.floor(off.t / 1000); s < off.t / 1000 + 60; s++) {
          if ((frames.get(s) ?? 0) >= 0.95 * fps) {
            back = Math.max(s - off.t / 1000, 0);
            break;
          }
        }
        m.recoveryS = Math.max(m.recoveryS, back);
      }
    }
  }
  return m;
}

// limit of a rule -> the value it bounds and its name in the messages
const LIMITS = {
  freezesOver1sMax: ['freezesOver1s', 'фризов дольше 1 с'],
  freezesPerMinMax: ['freezesPerMin', 'фризов в минуту'],
  latencyP95MsMax: ['latencyP95Ms', 'задержка p95, мс'],
  idrPerMinMax: ['idrPerMin', 'запросов IDR в минуту'],
  hitchesPerMinMax: ['hitchesPerMin', 'ровность: интервалов длиннее двух в минуту'],
  recoverySMax: ['recoveryS', 'возврат после снятия лимита, с'],
};

const f1 = (x) => (x == null ? '-' : Number.isFinite(x) ? x.toFixed(1) : 'не вернулся');

function stream(runDirs, rules, failures, missing) {
  const all = repeats(runDirs);
  const rows = [
    '| правило | ячейка | повторов | мин | фризов > 1 с | фризов/мин | отправка→кадр p95, мс | интервалов > 2×/мин | IDR/мин | возврат, с | в пороге |',
    '|---|---|---|---|---|---|---|---|---|---|---|',
  ];
  for (const rule of rules) {
    const re = new RegExp(rule.cell);
    const cells = Map.groupBy(all.filter((r) => re.test(r.cell)), (r) => r.cell);
    let judged = 0;
    for (const [cell, reps] of [...cells].sort()) {
      const ms = reps.map(measure).filter((m) => !rule.minMinutes || m.minutes >= rule.minMinutes * 0.98);
      if (!ms.length) continue;
      judged++;
      const worst = (k) => (ms.some((m) => m[k] == null) ? null : Math.max(...ms.map((m) => m[k])));
      const w = Object.fromEntries(Object.values(LIMITS).map(([k]) => [k, worst(k)]));
      const bad = [];
      let whole = true;
      for (const [limit, [k, name]] of Object.entries(LIMITS)) {
        if (rule[limit] === undefined) continue;
        if (w[k] == null) {
          missing.push(`${rule.id}: ${cell}: нет данных для порога «${name}»`);
          whole = false;
        } else if (w[k] > rule[limit]) bad.push(`${name}: ${f1(w[k])} (порог ${rule[limit]})`);
      }
      failures.push(...bad.map((b) => `${rule.id}: ${cell}: ${b}`));
      rows.push(`| ${rule.id} | ${cell} | ${ms.length} | ${f1(Math.min(...ms.map((m) => m.minutes)))} | ${w.freezesOver1s ?? '-'} | ${f1(w.freezesPerMin)} | ${f1(w.latencyP95Ms)} | ${f1(w.hitchesPerMin)} | ${f1(w.idrPerMin)} | ${f1(w.recoveryS)} | ${bad.length ? 'нет' : whole ? 'да' : NONE} |`);
    }
    if (!judged) {
      const long = rule.minMinutes ? ` длиной от ${rule.minMinutes} мин` : '';
      missing.push(`${rule.id}: нет годного прогона${long} (ячейка ${rule.cell})`);
      rows.push(`| ${rule.id} | ${NONE} |${' - |'.repeat(8)} ${NONE} |`);
    }
  }
  return rows.join('\n') + '\n';
}

/** The tables, what is worse than its threshold, and what is not there. A result file without a needed field throws. */
export function evaluate({ ours, ref, streamRuns, thresholds }) {
  const failures = [];
  const missing = [];
  const q = quality(ours, ref, thresholds.quality, failures, missing);
  const s = stream(streamRuns, thresholds.stream, failures, missing);
  return { markdown: `## Картинка: мы против эталонов\n\n${q}\n## Поток: стенд streamload\n\n${s}`, failures, missing };
}
