#!/usr/bin/env node
// streamgate (E30-GATE-1): one command "ours against the references", from results that already exist.
//
//   node tools/streamgate.mjs --ours D:/echofog-clips/results/real-idr10 --ref D:/echofog-clips/results/ref \
//     --stream <run dir of tools/streamload>[,<run dir>...] [--thresholds tools/streamgate-thresholds.json] [--out table.md]
//
// --ours: the <clip>-<scenario>-r<k>.json of pic-m-sweep; --ref: the <clip>-<scenario>-<profile>-r<k>.json of pic-m-ref;
// --stream: directories holding <cell>/rep<N>/out of the stream-load stand. The thresholds are in the json beside this file.
// Exit code: 0 all within the thresholds; 1 something is worse; 2 something is missing or unreadable (also when
// something else is worse). The relay cells of the remote machine and capture-to-screen latency are not read yet.
import { readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { evaluate } from './streamgate-lib.mjs';

const arg = (name, def) => {
  const i = process.argv.indexOf('--' + name);
  return i > 0 ? process.argv[i + 1] : def;
};

try {
  const thresholds = JSON.parse(readFileSync(arg('thresholds', join(dirname(fileURLToPath(import.meta.url)), 'streamgate-thresholds.json')), 'utf8'));
  const r = evaluate({ ours: arg('ours'), ref: arg('ref'), streamRuns: (arg('stream') ?? '').split(',').filter(Boolean), thresholds });
  console.log(r.markdown);
  if (arg('out')) writeFileSync(arg('out'), r.markdown);
  if (r.failures.length) console.error(`Хуже порога (${r.failures.length}):\n` + r.failures.join('\n'));
  if (r.missing.length) console.error(`Не хватает данных (${r.missing.length}):\n` + r.missing.join('\n'));
  process.exitCode = r.missing.length ? 2 : r.failures.length ? 1 : 0;
} catch (e) {
  console.error('streamgate: ' + e.message);
  process.exitCode = 2;
}
