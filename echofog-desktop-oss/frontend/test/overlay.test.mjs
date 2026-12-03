import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  FRAME_GRID, PALETTE, frameRect, pointToFrame, frameToPoint, personColor, colorCss, segmentAlpha, visiblePoints,
  SCRAWL_MAX, DANMAKU_MAX, crossingSeconds, createLanes, validComment, stillComments, overlayStill,
  throwPose, throwMotion, tileHitMode, overlayModes, HUD_TOP,
} from '../src/lib/overlay.js';
import { TONES } from '../src/lib/tones.js';
import { toneStyle } from '../src/lib/toneregistry.js';
import call from '../src/lib/i18n/ns/call.js';

// The overlay over a stream: scrawls and running comments (docs/protocol/v2/call-scrawls.md, call-danmaku.md).

test('the frame is the picture, not the window: letterbox', () => {
  // a 16:9 picture in a square box: bars above and below
  assert.deepEqual(frameRect(900, 900, 1920, 1080), { x: 0, y: 196.875, w: 900, h: 506.25 });
  // a 16:9 picture in a very wide box: bars at the sides
  const wide = frameRect(1600, 400, 1920, 1080);
  assert.equal(wide.h, 400);
  assert.ok(Math.abs(wide.w - 711.111) < 0.01);
  assert.ok(Math.abs(wide.x - (1600 - wide.w) / 2) < 1e-9);
  // a picture that fills the box exactly
  assert.deepEqual(frameRect(1280, 720, 1920, 1080), { x: 0, y: 0, w: 1280, h: 720 });
  // a stream whose size is not known yet is taken as 16:9, never a division by zero
  assert.deepEqual(frameRect(1280, 720, 0, 0), { x: 0, y: 0, w: 1280, h: 720 });
  assert.deepEqual(frameRect(0, 0, 1920, 1080), { x: 0, y: 0, w: 0, h: 0 });
});

test('a pointer on a black bar draws nothing, and one on the picture is a fraction of the picture', () => {
  const r = frameRect(900, 900, 1920, 1080); // bars above (0..196.875) and below
  assert.equal(pointToFrame(450, 100, r), null, 'on the upper bar');
  assert.equal(pointToFrame(450, 800, r), null, 'on the lower bar');
  assert.equal(pointToFrame(-1, 450, r), null);
  assert.deepEqual(pointToFrame(0, 196.875, r), { x: 0, y: 0 });
  assert.deepEqual(pointToFrame(900, 196.875 + 506.25, r), { x: FRAME_GRID, y: FRAME_GRID });
  const mid = pointToFrame(450, 450, r);
  assert.ok(Math.abs(mid.x - FRAME_GRID / 2) <= 1 && Math.abs(mid.y - FRAME_GRID / 2) <= 1);
});

test('the same point lands on the same part of the picture in windows of any shape', () => {
  const a = frameRect(1280, 720, 1920, 1080);
  const b = frameRect(700, 900, 1920, 1080); // a tall window: bars above and below
  const p = pointToFrame(a.x + a.w * 0.25, a.y + a.h * 0.75, a);
  const q = frameToPoint(p.x, p.y, b);
  assert.ok(Math.abs((q.px - b.x) / b.w - 0.25) < 0.001, 'a quarter across');
  assert.ok(Math.abs((q.py - b.y) / b.h - 0.75) < 0.001, 'three quarters down');
});

test('every person has one colour, 2 to 11, from the node ID: the vectors of the Go side', () => {
  assert.equal(PALETTE.length, 12);
  assert.equal(personColor('00'.repeat(32)), 7);
  assert.equal(personColor('000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f'), 9);
  assert.equal(personColor('ff'.repeat(32)), 9);
  for (let i = 0; i < 200; i++) {
    const id = (i * 2654435761 >>> 0).toString(16).padStart(8, '0').repeat(8);
    const c = personColor(id);
    assert.ok(c >= 2 && c <= 11, id);
    assert.equal(personColor(id), c);
    assert.match(colorCss(c), /^#[0-9a-f]{6}$/);
  }
  assert.equal(personColor('not hex'), 2, 'a broken ID still has a colour of the range');
});

test('a scrawl fades out in the last 600 ms of its three seconds', () => {
  assert.equal(segmentAlpha(0), 1);
  assert.equal(segmentAlpha(2400), 1);
  assert.ok(Math.abs(segmentAlpha(2700) - 0.5) < 1e-9);
  assert.equal(segmentAlpha(3000), 0);
  assert.equal(segmentAlpha(9999), 0);
  // a still view does not fade, and goes after the same three seconds
  assert.equal(segmentAlpha(2900, true), 1);
  assert.equal(segmentAlpha(3000, true), 0);
});

test('a segment is drawn by the time of its points, and a still view draws all of it at once', () => {
  const seg = { points: [{ t: 0, x: 1, y: 1 }, { t: 100, x: 2, y: 2 }, { t: 300, x: 3, y: 3 }] };
  assert.equal(visiblePoints(seg, 50, false).length, 1);
  assert.equal(visiblePoints(seg, 100, false).length, 2);
  assert.equal(visiblePoints(seg, 5000, false).length, 3);
  assert.equal(visiblePoints(seg, 0, true).length, 3, 'still: whole, at once');
});

test('a longer comment crosses faster; a short one is slow enough to read', () => {
  assert.ok(Math.abs(crossingSeconds(1) - 8.94) < 1e-9);
  assert.ok(Math.abs(crossingSeconds(60) - 5.4) < 1e-9);
  for (let n = 1; n < 60; n++) assert.ok(crossingSeconds(n + 1) < crossingSeconds(n));
  assert.equal(crossingSeconds(500), 5.4, 'the text is at most 60 long; a longer value is clamped');
});

function rng(seed) { let s = seed >>> 0; return () => ((s = (Math.imul(s, 1664525) + 1013904223) >>> 0) / 2 ** 32); }

test('two comments on one track never overlap at any moment, whatever arrives', () => {
  const W = 1280;
  const lanes = createLanes(W, 720, 28);
  const rand = rng(7);
  const placed = [];
  let now = 0;
  for (let i = 0; i < 600; i++) {
    now += Math.floor(rand() * 60);
    const len = 1 + Math.floor(rand() * 60);
    const w = len * 14 + 20;
    const p = lanes.place({ id: i, width: w, length: len, now });
    if (p) placed.push({ ...p, width: w });
  }
  assert.ok(placed.length > 50, 'comments are shown');
  assert.ok(placed.length < 600, 'a flood is dropped, not queued');
  const byLane = new Map();
  for (const p of placed) {
    if (!byLane.has(p.lane)) byLane.set(p.lane, []);
    byLane.get(p.lane).push(p);
  }
  for (const list of byLane.values()) {
    for (let i = 0; i < list.length; i++) {
      for (let j = i + 1; j < list.length; j++) {
        const a = list[i];
        const b = list[j];
        const end = Math.min(a.startMs + a.duration * 1000, b.startMs + b.duration * 1000);
        for (let t = Math.max(a.startMs, b.startMs); t <= end; t += 25) {
          const ax = W - a.speed * ((t - a.startMs) / 1000);
          const bx = W - b.speed * ((t - b.startMs) / 1000);
          const [l, r] = ax < bx ? [a, b] : [b, a];
          const lx = Math.min(ax, bx);
          const rx = Math.max(ax, bx);
          assert.ok(lx + l.width <= rx + 0.5, `overlap on lane ${a.lane} at ${t} ms`);
          assert.ok(r);
        }
      }
    }
  }
});

test('the lanes stay inside the top four-fifths of the frame, and what is on screen at once is bounded', () => {
  const lanes = createLanes(1280, 720, 28);
  assert.equal(lanes.count, Math.floor((720 * 0.8) / 28));
  let shown = 0;
  for (let i = 0; i < 200; i++) if (lanes.place({ id: i, width: 100, length: 5, now: 0 })) shown++;
  assert.ok(shown <= lanes.count, 'at one instant no more than one comment per track');
  assert.ok(DANMAKU_MAX >= 12 && SCRAWL_MAX === 400);
});

test('a comment is 1 to 60 characters on one line, plain text', () => {
  assert.equal(validComment('  привет  '), 'привет');
  assert.equal(validComment('я'.repeat(60)), 'я'.repeat(60));
  assert.equal(validComment('я'.repeat(61)), null);
  assert.equal(validComment('   '), null);
  assert.equal(validComment(''), null);
  assert.equal(validComment(null), null);
  assert.equal(validComment('a\nb'), null);
  assert.equal(validComment('a\u0007b'), null);
  assert.equal(validComment('a‮b'), null);
  assert.equal(validComment('a⁦b'), null);
  assert.equal(validComment('a b'), null);
  assert.equal(validComment('😀'.repeat(60)), '😀'.repeat(60), 'counted in characters, not in UTF-16 units');
  assert.equal(validComment('😀'.repeat(61)), null);
});

test('each of the nine tones changes the look of a comment, and an unknown one does not', () => {
  const looks = new Set();
  for (const tone of TONES) {
    const s = toneStyle(tone);
    assert.ok(Object.keys(s).length > 0, tone);
    looks.add(JSON.stringify(s));
  }
  assert.equal(looks.size, 9, 'nine different looks');
  assert.deepEqual(toneStyle('opera'), {});
  assert.deepEqual(toneStyle(''), {});
  assert.deepEqual(toneStyle(undefined), {});
});

test('a still view shows the latest three comments, each for four seconds', () => {
  const list = [
    { id: 1, text: 'a', at: 0 }, { id: 2, text: 'b', at: 1000 }, { id: 3, text: 'c', at: 2000 },
    { id: 4, text: 'd', at: 3000 }, { id: 5, text: 'e', at: 3500 },
  ];
  assert.deepEqual(stillComments(list, 4000).map((x) => x.text), ['c', 'd', 'e']);
  assert.deepEqual(stillComments(list, 7200).map((x) => x.text), ['e'], 'the old ones are gone after four seconds');
  assert.deepEqual(stillComments(list, 9000), []);
});

test('a still view is chosen by the system or by the user', () => {
  assert.equal(overlayStill(false, false), false);
  assert.equal(overlayStill(true, false), true);
  assert.equal(overlayStill(false, true), true);
});

test('the keys of the overlay exist in both languages in a neutral form', () => {
  const keys = ['call.ov.draw', 'call.ov.drawOff', 'call.ov.comment', 'call.ov.commentPlaceholder', 'call.ov.send', 'call.ov.showComments',
    'call.ov.hideComments', 'call.ov.showScrawls', 'call.ov.hideScrawls', 'call.ov.roomScrawlsOff', 'call.ov.roomScrawlsOn',
    'call.ov.roomCommentsOff', 'call.ov.roomCommentsOn', 'call.ov.tooFast', 'call.ov.offInRoom', 'call.ov.tooLong', 'call.ov.noStream'];
  for (const lang of ['en', 'ru']) for (const k of keys) assert.ok(call[lang][k], `${lang}: ${k}`);
  // neutral Russian: no past-tense verbs with a gender ending in these short texts
  for (const k of keys) assert.doesNotMatch(call.ru[k], /(?:^|\s)(?:Вы|Ты)\s+\p{L}+(?:ал|ла|ил|ила)(?:\s|$)/u, k);
});

// ---- the tails of the acceptance (MSG-FUN-4 T4, T5, T6) ----------------------------------------------------------

const ch = (...cps) => String.fromCodePoint(...cps); // the characters by number: they are invisible in a source file

test('T5: a comment shows something visible: no invisible formatting, no marks that tower, no text of marks only', () => {
  for (const bad of [
    'a' + ch(0x200b) + 'b', ch(0x200d), 'a' + ch(0x200e) + 'b', 'a' + ch(0x2060) + 'b', 'a' + ch(0xad) + 'b', 'a' + ch(0xfeff) + 'b',
    'a' + ch(0x61c) + 'b', ch(0x301, 0x301, 0x301), 'a' + ch(0x300, 0x301, 0x302, 0x303, 0x304, 0x305), ch(0x200b, 0x200b, 0x200b),
  ]) assert.equal(validComment(bad), null, JSON.stringify(bad));
  for (const good of ['привет', 'и' + ch(0x306), ch(0x1f468, 0x200d, 0x1f469, 0x200d, 0x1f467), ch(0x2764, 0xfe0f), 'a' + ch(0x301, 0x302)]) {
    assert.equal(validComment(good), good, JSON.stringify(good));
  }
});

test('T6: the tracks start below the player HUD, so a comment never runs over its title, LIVE and buttons', () => {
  assert.ok(HUD_TOP >= 40, 'the HUD is about 40 px tall');
  const lanes = createLanes(1280, 720, 28, { top: HUD_TOP });
  assert.equal(lanes.top(0), HUD_TOP);
  assert.equal(lanes.count, Math.floor((720 * 0.8 - HUD_TOP) / 28));
  for (let i = 0; i < lanes.count; i++) {
    assert.ok(lanes.top(i) >= HUD_TOP, 'lane ' + i);
    assert.ok(lanes.top(i) + 28 <= 720 * 0.8 + 1e-9, 'inside the top four-fifths, lane ' + i);
  }
  const p = lanes.place({ width: 100, length: 5, now: 0 });
  assert.equal(p.y, lanes.top(p.lane));
  assert.ok(p.y >= HUD_TOP);
  // a frame too small for any track under the HUD still has one (the picture is never without comments)
  assert.equal(createLanes(300, 100, 28, { top: HUD_TOP }).count, 1);
  // the default is what the first version did
  assert.equal(createLanes(1280, 720, 28).top(0), 0);
});

test('T4: a throw under reduced motion is a still picture on the avatar it was thrown at; otherwise it flies', () => {
  assert.equal(throwMotion(false, false), 'fly');
  assert.equal(throwMotion(true, false), 'still', 'the system asks for reduced motion');
  assert.equal(throwMotion(false, true), 'still', 'the user turned motion off in the app (.still)');
  const box = { left: 100, top: 50, width: 1000, height: 600 };
  const tile = { left: 700, top: 250, width: 200, height: 120 };
  assert.deepEqual(throwPose(box, tile), { x0: 60, y0: 540, x1: 700, y1: 260 });
  assert.deepEqual(throwPose(box, null), { x0: 60, y0: 540, x1: 500, y1: 300 }, 'a target with no tile on this screen lands in the centre');
  assert.equal(tileHitMode(false, false), 'shake');
  assert.equal(tileHitMode(true, false), 'ring');
  assert.equal(tileHitMode(false, true), 'ring');
});

test('T4: under reduced motion the overlay draws scrawls whole and shows comments as lines, otherwise by time and running', () => {
  assert.deepEqual(overlayModes(false), { scrawl: 'timed', comments: 'run' });
  assert.deepEqual(overlayModes(true), { scrawl: 'whole', comments: 'lines' });
});
