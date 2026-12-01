#!/usr/bin/env node
// streamlog-merge (STREAM-METRICS-1b): puts the sender's and the viewer's stream logs (format
// echofog-stream-log/2) into one series on the sender's seconds. The viewer's clock is moved by the
// clockCorrMs its log carries: the sender's minus the viewer's correction, then the seconds are matched.
//
//   node tools/streamlog-merge.mjs sender.json viewer.json > merged.json
//
// The output is { format, columns, rows }: columns s.<name> are the sender's, v.<name> the viewer's.
// It needs no network and writes nothing but the result to stdout.

import { readFileSync } from 'node:fs';
import { parseLog, mergeLogs } from '../frontend/src/lib/services/streamlog2.js';

const [senderPath, viewerPath] = process.argv.slice(2);
if (!senderPath || !viewerPath) {
    process.stderr.write('usage: node tools/streamlog-merge.mjs sender.json viewer.json\n');
    process.exit(2);
}

const sender = parseLog(readFileSync(senderPath, 'utf8'));
const viewer = parseLog(readFileSync(viewerPath, 'utf8'));
if (sender.head.streamId && viewer.head.streamId && sender.head.streamId !== viewer.head.streamId) {
    process.stderr.write('the two logs are of different streams\n');
    process.exit(1);
}

process.stdout.write(JSON.stringify(mergeLogs(sender, viewer)) + '\n');
