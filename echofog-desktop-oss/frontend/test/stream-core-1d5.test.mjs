import { test } from 'node:test';
import assert from 'node:assert/strict';
import { COLUMNS, rowOf, toObjects } from '../src/lib/services/streamlog2.js';
import { rates } from '../src/lib/services/streamrates.js';

// Docking with the core at 1d5fd565 (v2-call-relay-2a): the field names of the core's StreamStatsDTO, as its JSON
// carries them (pointer fields with omitempty: absent when the core has no figure). A log built from these
// answers has no empty cell where the core gives a field.
const at0 = {
  own: false, unitsSent: 0, delivered: 0, lost: 0, nacked: 0, retransmitted: 0, recovered: 0, sendKbps: 0, videoSent: 0,
  videoDropped: 0, videoFailed: 0, keyframesServed: 0, netDroppedOut: 0, netDroppedIn: 0,
  rxPackets: 100, rxBytes: 50000, rxDup: 0, rxReordered: 0, nackRepaired: 0, lateAfterGiveUp: 0, incomplete: 0,
  keyframeRequests: 0, audSent: 0, audDelivered: 0, audDropped: 0, bridgeRtp: 0, bridgeDropped: 0, bridgeRestarts: 0,
  fecPackets: 0, lostFinal: 0, portDroppedIn: 0, sessionDroppedIn: 0, rateDroppedIn: 0, muxDropFull: 0, muxDropAged: 0,
  clockCorrMs: -20,
};
const at1 = {
  ...at0, sendKbps: 2600, videoSent: 900, netDroppedIn: 4, lost: 3, nacked: 5, recovered: 2, lostFinal: 1,
  keyframesServed: 2, rxPackets: 1100, rxBytes: 175000, rxDup: 2, rxReordered: 7, nackRepaired: 4, lateAfterGiveUp: 1,
  incomplete: 1, keyframeRequests: 3, audSent: 50, audDelivered: 48, audDropped: 2, bridgeRtp: 1000, bridgeDropped: 1,
  bridgeRestarts: 0, fecPackets: 30, portDroppedIn: 6, sessionDroppedIn: 2, rateDroppedIn: 1, muxDropFull: 3, muxDropAged: 1,
  // gauges, as of now
  own: false, targetKbps: 2500, presetKbps: 4000, carriedKbps: 2200, step: 2, state: 'hold', cutReason: 'queue',
  appLimited: false, encOutKbps: 2400, viewers: 3, path: 'relay', pathId: 7, rttMs: 42.5, rttMinMs: 38.1, cwndKbps: 9000,
  inflight: 12000, quicLost: 2, muxQueue: 5, muxQueueMax: 40, maxBurst: 12, portQueue: 3, portQueueMax: 9,
  rxJitterMs: 3.4, assembleMsP50: 12, assembleMsP95: 48, fecPct: 6.5, fbKbps: 2300, fbLoss: 1.2, fbDelayMs: 35, fbStep: 2,
  cpuPct: 7.5, memMB: 310.2,
};

test('the rows of a log built from the core\'s answer carry every field the core gives', () => {
  const r = rates({ at: 0, browser: {}, node: at0, pacerMs: 0 }, { at: 1000, browser: {}, node: at1, pacerMs: 4.5 }, false);
  const o = toObjects(COLUMNS, [rowOf(r)])[0];
  const expect = {
    'enc.outKbps': 2400, 'rate.cap': 2600, 'enc.targetKbps': 2500, 'enc.appLimited': 0, 'enc.keyframesServed': 2,
    'rate.step': 2, 'rate.state': 'hold', 'rate.reason': 'queue', 'rate.carriedKbps': 2200, 'rate.viewers': 3,
    'net.path': 'relay', 'path.id': 7, 'net.rttMs': 42.5, 'net.rttMinMs': 38.1, 'net.cwndKbps': 9000,
    'net.inflight': 12000, 'net.quicLost': 2, 'mux.queue': 5, 'mux.queueMax': 40, 'mux.dropOut': 0, 'mux.dropIn': 4,
    'mux.dropFull': 3, 'mux.dropAged': 1, 'mux.sessionDropIn': 2, 'mux.rateDropIn': 1, 'port.dropIn': 6,
    'port.queue': 3, 'port.queueMax': 9, 'pace.queueMs': 5, 'pace.maxBurst': 12, 'fec.pct': 6.5, 'fec.packets': 30,
    'rx.kbps': 1000, 'rx.packets': 1000, 'rx.reordered': 7, 'rx.dup': 2, 'rx.jitterMs': 3.4, 'rx.assembleP50Ms': 12,
    'rx.assembleP95Ms': 48, 'rx.incomplete': 1, 'rx.lateAfterGiveUp': 1, 'rx.keyframeRequests': 3, 'rx.nackRepaired': 4,
    'rx.lostFinal': 1, 'rx.gaps': 3, 'rx.fecRepaired': 2, 'fb.kbps': 2300, 'fb.loss': 1.2, 'fb.delayMs': 35, 'fb.step': 2,
    'tx.packetsOut': 900, 'aud.sent': 50, 'aud.delivered': 48, 'aud.dropped': 2, 'bridge.rtp': 1000, 'bridge.dropped': 1,
    'bridge.restarts': 0, 'sys.cpuPct': 7.5, 'sys.memMB': 310,
  };
  for (const [col, want] of Object.entries(expect)) {
    assert.ok(COLUMNS.includes(col), 'column ' + col);
    assert.equal(o[col], want, col);
  }
});

test('the window works out the receive rate from the total of received bytes', () => {
  const r = rates({ at: 0, browser: {}, node: at0 }, { at: 2000, browser: {}, node: at1 }, false);
  assert.equal(Math.round(r.rxKbps), 500, '125000 bytes in two seconds');
});

test('a figure the core does not send stays an empty cell: carrier until the core adds it', () => {
  const r = rates({ at: 0, browser: {}, node: at0 }, { at: 1000, browser: {}, node: at1 }, false);
  const o = toObjects(COLUMNS, [rowOf(r)])[0];
  assert.equal(o['path.carrier'], null);
  assert.equal(o['enc.targetKbps'] !== null, true);
});
