#!/usr/bin/env node
// freeze-stress (STREAM-FREEZE-2): runs the tile backdrops' frame loop (the real loop.js) for N seconds at
// 30 frames a second, with every function switched on, exceptions thrown into some of them, a slow one, and
// CPU load on the other cores. Prints what each healthy function drew and whether anything escaped the loop.
//
//   node tools/freeze-stress.mjs [seconds=600] [--force]
//
// It does not run while the owner is in a call: it reads the end of the owner's app log first (WORKER-BRIEF §3),
// and refuses when the last "joining the call" has no "leaving the call" after it. --force skips that check
// and is for the test machine only.

import { Worker, isMainThread, parentPort, workerData } from 'node:worker_threads';
import { readFileSync, existsSync } from 'node:fs';
import { cpus, homedir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const LOG = process.env.ECHOFOG_LOG || join(homedir(), 'AppData', 'Local', 'EchoFog', 'echofog.log');

function callIsRunning(path) {
  if (!existsSync(path)) return false; // no log here: nothing to protect
  const lines = readFileSync(path, 'utf8').split('\n');
  let inCall = false;
  for (const l of lines) {
    if (l.includes('joining the call')) inCall = true;
    else if (l.includes('leaving the call') || l.includes('Left call room')) inCall = false;
  }
  return inCall;
}

if (isMainThread) {
  const args = process.argv.slice(2);
  const force = args.includes('--force');
  const seconds = Number(args.find((a) => /^\d+$/.test(a))) || 600;
  if (!force && callIsRunning(LOG)) {
    process.stderr.write(`the owner is in a call (${LOG}): not running the stress now\n`);
    process.exit(3);
  }
  const { cpuLoad, run } = await import('./freeze-stress-lib.mjs');
  const burners = Math.max(1, cpus().length - 1);
  const workers = [];
  for (let i = 0; i < burners; i++) {
    workers.push(new Worker(fileURLToPath(import.meta.url), { workerData: { seconds: seconds + 2 } }));
  }
  const result = await run({ seconds, load: cpuLoad });
  for (const w of workers) w.terminate();
  process.stdout.write(JSON.stringify(result, null, 2) + '\n');
} else {
  // a CPU burner: spins until its time is up
  const until = Date.now() + workerData.seconds * 1000;
  let x = 0;
  while (Date.now() < until) x += Math.sqrt(x + 1);
  parentPort?.postMessage(x > 0);
}
