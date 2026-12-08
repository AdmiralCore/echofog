import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtempSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { SCENARIOS } from './pic-m-sweep.mjs';
import { collectLines } from './pic-m-ref.mjs';

test('the sweep has the Discord point, 1080p60 at 8 Mbit/s', () => {
  const s = SCENARIOS.find((x) => x.name === '1080p60@8');
  assert.deepEqual([s.size, s.fps, s.kbps, s.master], ['1920x1080', 60, 8000, '2160p60']);
});

test('lines put our runs beside the references, the repeats averaged', () => {
  const ours = mkdtempSync(join(tmpdir(), 'ours-'));
  const refs = mkdtempSync(join(tmpdir(), 'refs-'));
  try {
    const put = (dir, name, vmafMean, vmafP5) => writeFileSync(join(dir, name + '.json'), JSON.stringify({ vmafMean, vmafP5 }));
    put(ours, 'cuts-1080p60_12-r1', 70, 50);
    put(ours, 'cuts-1080p60_12-r2', 71, 52);
    put(refs, 'cuts-1080p60_12-sunshine-r1', 75, 60);
    put(refs, 'cuts-1080p60_12-obs-ll-r1', 74, 61);
    const lines = collectLines(ours, refs);
    assert.equal(lines.length, 1);
    assert.deepEqual([lines[0].clip, lines[0].scenario, lines[0].ours.vmafMean, lines[0].ours.vmafP5, lines[0].spread, lines[0].sunshine.vmafMean], ['cuts', '1080p60@12', 70.5, 51, 1, 75]);
    assert.equal(lines[0]['obs-default'], undefined);
  } finally {
    rmSync(ours, { recursive: true, force: true });
    rmSync(refs, { recursive: true, force: true });
  }
});

test('lines carry the bitrate of the picture, the mean of the repeats', () => {
  const ours = mkdtempSync(join(tmpdir(), 'ours-'));
  const refs = mkdtempSync(join(tmpdir(), 'refs-'));
  try {
    const put = (dir, name, pictureMbps) => writeFileSync(join(dir, name + '.json'), JSON.stringify({ vmafMean: 80, vmafP5: 70, pictureMbps }));
    put(ours, 'cuts-1080p60_12-r1', 10);
    put(refs, 'cuts-1080p60_12-sunshine-r1', 8);
    put(refs, 'cuts-1080p60_12-sunshine-r2', 9);
    const [line] = collectLines(ours, refs);
    assert.deepEqual([line.ours.pictureMbps, line.sunshine.pictureMbps], [10, 8.5]);
  } finally {
    rmSync(ours, { recursive: true, force: true });
    rmSync(refs, { recursive: true, force: true });
  }
});
