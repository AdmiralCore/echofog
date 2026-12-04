import { test } from 'node:test';
import assert from 'node:assert/strict';
import { PROFILES, refArgs, packetsCSV, parity, compareTable, pictureStats } from './pic-m-ref-lib.mjs';
import { parseFrameCSV } from './vmaf-lib.mjs';

const after = (a, flag) => a[a.indexOf(flag) + 1];
const base = { ref: 'c.mkv', size: '1920x1080', fps: 60, kbps: 12000, out: 'x.h264' };

test('every reference keeps a keyframe every 10 s and the asked bitrate, scaled as our bench scales', () => {
  for (const p of Object.keys(PROFILES)) {
    const a = refArgs({ ...base, profile: p });
    assert.equal(after(a, '-g'), '600', p);
    assert.equal(after(a, '-b:v'), '12000k', p);
    assert.equal(after(a, '-maxrate'), '12000k', p);
    assert.equal(after(a, '-c:v'), 'h264_nvenc', p);
    assert.equal(after(a, '-rc'), 'cbr', p);
    assert.equal(after(a, '-multipass'), 'qres', p);
    assert.match(after(a, '-vf'), /scale=1920:1080:flags=bicubic/, p);
    assert.ok(a.indexOf('-r') < a.indexOf('-i'), p + ': frames are paced by number, not by the clip\'s millisecond stamps');
    assert.equal(a.at(-1), 'x.h264');
  }
});

test('Sunshine: P1, ultra low latency, a buffer of one frame, no AQ, no B frames', () => {
  const a = refArgs({ ...base, profile: 'sunshine' });
  assert.deepEqual(['-preset', '-tune', '-bufsize', '-spatial-aq', '-bf', '-rc-lookahead'].map((f) => after(a, f)), ['p1', 'ull', '200000', '0', '0', '0']);
});

test('OBS low latency: P5, ll, a buffer of 1 s, spatial AQ, no B frames and no lookahead', () => {
  const a = refArgs({ ...base, profile: 'obs-ll' });
  assert.deepEqual(['-preset', '-tune', '-bufsize', '-spatial-aq', '-bf', '-rc-lookahead'].map((f) => after(a, f)), ['p5', 'll', '12000000', '1', '0', '0']);
});

test('OBS defaults: P5, hq, two B frames, lookahead, spatial AQ 8 and temporal AQ', () => {
  const a = refArgs({ ...base, profile: 'obs-default' });
  assert.deepEqual(['-preset', '-tune', '-bf', '-spatial-aq', '-aq-strength', '-temporal-aq'].map((f) => after(a, f)), ['p5', 'hq', '2', '1', '8', '1']);
  assert.ok(+after(a, '-rc-lookahead') > 0);
});

test('an unknown profile is an error', () => {
  assert.throws(() => refArgs({ ...base, profile: 'discord' }), /discord/);
});

test('ffprobe packets become the frame CSV the score reads', () => {
  const rows = parseFrameCSV(packetsCSV('52000,K__\r\n1200,___\r\n900,___\r\n'));
  assert.deepEqual(rows.map((r) => [r.frame, r.bytes, r.type, r.qp]), [[0, 52000, 'I', 0], [1, 1200, 'P', 0], [2, 900, 'P', 0]]);
  assert.throws(() => packetsCSV(''), /no packets/);
});

test('on a par: mean not under Sunshine nor under OBS low latency minus 1, p5 not more than 2 under either', () => {
  const s = (vmafMean, vmafP5) => ({ vmafMean, vmafP5 });
  assert.equal(parity(s(90, 80), s(90, 82), s(91, 81)).ok, true);
  assert.equal(parity(s(89.9, 80), s(90, 80), s(90, 80)).ok, false, 'under Sunshine');
  assert.equal(parity(s(90, 80), s(88, 80), s(91.1, 80)).ok, false, 'more than 1 under OBS');
  assert.equal(parity(s(95, 77.9), s(90, 80), s(90, 70)).ok, false, 'p5');
  assert.deepEqual(parity(s(90, 80), s(92, 80), s(90, 85)).gap, { sunshine: -2, obsLL: 0, p5: -5 });
});

test('the table names the gap to each reference and the verdict per clip', () => {
  const s = (vmafMean, vmafP5) => ({ vmafMean, vmafP5 });
  const t = compareTable([{ clip: 'cuts', scenario: '1080p60@12', ours: s(72, 57), sunshine: s(75, 60), 'obs-ll': s(74, 61), 'obs-default': s(82, 70), spread: 0.01 }]);
  assert.match(t, /\| cuts \| 1080p60@12 \| 72\.0 \/ 57\.0 \| 75\.0 \/ 60\.0 \| 74\.0 \/ 61\.0 \| 82\.0 \/ 70\.0 \|.*\| -10\.0 \| нет \|/);
});

test('pictureStats: filler units (type 12) are counted out of the bitrate of the picture', () => {
  const stream = Buffer.from([
    0, 0, 0, 1, 0x67, 1, 2, // SPS
    0, 0, 1, 0x0c, 0xff, 0xff, 0xff, 0x80, // filler, short start code: 8 bytes
    0, 0, 0, 1, 0x65, 9, 9, // a slice
    0, 0, 0, 1, 0x0c, 0xff, 0x80, // filler at the end: 7 bytes
  ]);
  assert.equal(stream.length, 29);
  const s = pictureStats(stream, 2, 60);
  assert.equal(s.fillerBytes, 15);
  assert.equal(s.pictureMbps, (14 * 8 * 60) / 2 / 1e6);
});

test('the table names the bitrate of the picture on every side', () => {
  const s = (pictureMbps) => ({ vmafMean: 90, vmafP5: 80, pictureMbps });
  const t = compareTable([{ clip: 'game3d', scenario: '1080p60@8', ours: s(7.38), sunshine: s(7.05), 'obs-ll': s(8.55), 'obs-default': s(undefined), spread: 0 }]);
  assert.match(t.split('\n')[0], /picture Mbit\/s ours \/ Sunshine \/ OBS ll \/ OBS default/);
  assert.match(t, /\| 7\.38 \/ 7\.05 \/ 8\.55 \/ - \|/);
});
