import test from 'node:test'
import assert from 'node:assert/strict'
import { stageSwitchItem, splitRoom, deviceIn, handQueue, withoutList, stageOn, suggestStage, myStanding, youKey, MAX_LISTENER_FACES } from '../src/lib/stage.js'
import { fromGroupEvent, dispatchGroupEvent, createBus, SWITCHES, EVENT_TYPES, switchKey } from '../src/lib/callevents.js'
import call from '../src/lib/i18n/ns/call.js'

// STAGE-UI-1: the pure parts of the stage screen. The core is the judge of who is heard; the screen only shows it, and never
// invents a speaker (a listener it does not know is a listener).
const A = 'a'.repeat(64), B = 'b'.repeat(64), C = 'c'.repeat(64), D = 'd'.repeat(64), B2 = 'e'.repeat(64)
const view = (o = {}) => ({ mode: 'stage', epoch: 2, speakers: [B], hosts: [{ account: A, devices: [A] }], hands: [], without: [], host: false, speaker: false, ...o })

test('in an open call everybody is on the stage of the screen and nobody is a listener', () => {
  const s = splitRoom([A, B, C], view({ mode: 'open' }))
  assert.deepEqual(s.speakers, [A, B, C]); assert.deepEqual(s.listeners, [])
  assert.deepEqual(splitRoom([A, B], null), { speakers: [A, B], listeners: [] })
  assert.equal(stageOn(view()), true); assert.equal(stageOn(view({ mode: 'open' })), false); assert.equal(stageOn(null), false)
})

test('in a stage the roster and the hosts speak, everybody else listens, in the order of the call', () => {
  const s = splitRoom([C, A, B, D], view())
  assert.deepEqual(s.speakers, [A, B]); assert.deepEqual(s.listeners, [C, D])
})

test('a host is a speaker by its device, whichever of its two devices is in the call', () => {
  const v = view({ hosts: [{ account: A, devices: [A, B2] }], speakers: [] })
  assert.deepEqual(splitRoom([B2, C], v).speakers, [B2])
})

test('the node told nothing yet: a stage with nobody known is all listeners, never a guess', () => {
  const s = splitRoom([C, D], view({ speakers: [], hosts: [] }))
  assert.deepEqual(s.speakers, []); assert.deepEqual(s.listeners, [C, D])
})

test('the device of an account is the one that is in the call', () => {
  assert.equal(deviceIn([A, B2], [C, B2]), B2)
  assert.equal(deviceIn([A, B2], [C]), '', 'an account that is not in the call has no device to name')
  assert.equal(deviceIn(undefined, [C]), '')
})

test('the hands are the host\'s queue, first raised first, only of people that are in the call', () => {
  const v = view({ host: true, hands: [{ account: C, devices: [C] }, { account: D, devices: [D] }, { account: B, devices: [B] }] })
  assert.deepEqual(handQueue(v, [A, C, B]).map((h) => h.peer), [C, B])
  assert.deepEqual(handQueue(view({ host: false, hands: [{ account: C, devices: [C] }] }), [C]), [], 'a listener sees no queue')
  assert.deepEqual(handQueue(null, [C]), [])
})

test('"without the stage" names the members the host may remove, from the call only', () => {
  const v = view({ host: true, without: [{ account: C, devices: [C] }, { account: D, devices: [D] }] })
  assert.deepEqual(withoutList(v, [A, C]).map((h) => h.peer), [C])
  assert.deepEqual(withoutList(view({ host: false, without: [{ account: C, devices: [C] }] }), [C]), [])
})

test('what the person is told of their own standing', () => {
  assert.equal(myStanding(view({ host: true, speaker: true })), 'host')
  assert.equal(myStanding(view({ speaker: true })), 'speaker')
  assert.equal(myStanding(view()), 'listener')
  assert.equal(myStanding(view({ waiting: true })), 'waiting')
  assert.equal(myStanding(view({ mode: 'open' })), 'open')
  assert.equal(myStanding(null), 'open')
  assert.equal(youKey('given'), 'call.stage.given'); assert.equal(youKey('taken'), 'call.stage.taken'); assert.equal(youKey('waiting'), 'call.stage.waiting'); assert.equal(youKey('x'), '')
})

test('the events of a stage enter the bus in the shape the screen reads, and nothing else does', () => {
  const st = fromGroupEvent({ kind: 'callstage', groupId: 'g', room: 'r', callId: 'c', phase: 'roster', mode: 'stage', epoch: 3, speakers: [B, 'junk', 5] })
  assert.equal(st.type, 'stage'); assert.equal(st.mode, 'stage'); assert.equal(st.epoch, 3); assert.deepEqual(st.speakers, [B])
  assert.equal(fromGroupEvent({ kind: 'callstage', mode: 'weird' }), null)
  const h = fromGroupEvent({ kind: 'callhand', groupId: 'g', room: 'r', callId: 'c', from: C, up: true })
  assert.equal(h.type, 'hand'); assert.equal(h.from, C); assert.equal(h.up, true)
  assert.equal(fromGroupEvent({ kind: 'callhand', up: true }), null, 'a hand with no sender')
  const y = fromGroupEvent({ kind: 'callyou', groupId: 'g', room: 'r', callId: 'c', phase: 'given' })
  assert.equal(y.type, 'you'); assert.equal(y.phase, 'given')
  assert.equal(fromGroupEvent({ kind: 'callyou', phase: 'bogus' }), null)
  const bus = createBus(); const seen = []
  bus.on('hand', (e) => seen.push(e.from))
  assert.equal(dispatchGroupEvent({ kind: 'callhand', from: C, up: false }, bus), true)
  assert.deepEqual(seen, [C])
})

test('the stage has a room switch with its labels in both languages', () => {
  assert.ok(SWITCHES.includes('stage')); assert.equal(EVENT_TYPES.stage.switch, 'stage')
  for (const lang of ['en', 'ru']) for (const part of ['on', 'off']) assert.ok(call[lang][switchKey('stage', part)], `${lang} ${part}`)
})

test('listener faces are bounded', () => { assert.ok(MAX_LISTENER_FACES >= 12 && MAX_LISTENER_FACES <= 60) })

// the screen keeps its promises in the source: a still version under reduced motion, no tile for a listener, the switch in the menu
import { readFileSync } from 'node:fs'
const panel = readFileSync(new URL('../src/lib/components/call/StagePanel.svelte', import.meta.url), 'utf8')
const room = readFileSync(new URL('../src/lib/components/call/CallStage.svelte', import.meta.url), 'utf8')
test('the panel follows the reduced-motion preference, and a listener has no tile in a stage', () => {
  assert.match(panel, /motionReduced\(reducedMotionPreferred\(\), \$reduceMotionPref\)/)
  assert.match(room, /splitRoom\(everyone, \$stageView\)\.speakers/)
  assert.match(room, /stageSwitchItem\(\$roomSwitches, \$t\)/)
  assert.doesNotMatch(panel, /setInterval|animate:|in:fly|in:scale/, 'nothing in the panel flashes or loops')
})

test('the menu row of the room switch offers the opposite of what the room has', () => {
  const t = (k) => k
  assert.deepEqual(stageSwitchItem({}, t), { id: 'sw:stage', icon: 'users', label: 'call.switch.stage.off' }, 'by default the stage is allowed: the row turns it off')
  assert.equal(stageSwitchItem({ stage: true }, t).label, 'call.switch.stage.off')
  assert.equal(stageSwitchItem({ stage: false }, t).label, 'call.switch.stage.on', 'off in the room: the row turns it on')
  assert.equal(stageSwitchItem(null, t).id, 'sw:stage')
})

test('a stage is suggested to whoever can start it, above eight people', () => {
  const nine = Array.from({ length: 9 }, (_, i) => 'p' + i)
  const host = view({ mode: 'open', host: true })
  assert.equal(suggestStage(host, nine), true)
  assert.equal(suggestStage(host, nine.slice(1)), false)
  assert.equal(suggestStage(view({ mode: 'open', host: false }), nine), false)
  assert.equal(suggestStage(view({ host: true }), nine), false)
  assert.equal(suggestStage(null, nine), false)
  assert.ok(call.ru['call.stage.suggest'] && call.en['call.stage.suggest'])
})
