import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { installDom, fakeClock, mount, unmountAll, byTag, all, flush, spyComponent } from './ui-harness.mjs';
import { SvelteComponent, init, safe_not_equal, create_slot, update_slot_base, get_all_dirty_from_scope, transition_in, transition_out, element, insert, detach, listen, bubble } from 'svelte/internal';

// STAGE-UI-1 (return 1): the real StagePanel on a fake DOM. What each test guards: who sees which buttons (the host's give, take,
// remove, start and end; the listener's hand and nothing of the host's), what a press asks of the store, and that a listener is
// never handed the host's controls by data alone.

installDom();
fakeClock();

/** A component that draws its default slot inside one element (what the parts of the panel that are not under test stand for);
 *  with `tag` button it also passes a click on. */
function slotted(tag) {
  return class extends SvelteComponent {
    constructor(o) {
      super();
      const self = this;
      init(this, o, (_s, $$props, $$invalidate) => {
        let { $$slots = {}, $$scope, disabled = false } = $$props;
        _s.$$set = ($$new) => {
          if ('$$scope' in $$new) $$invalidate(1, ($$scope = $$new.$$scope));
          if ('disabled' in $$new) $$invalidate(2, (disabled = $$new.disabled));
        };
        return [$$slots, $$scope, disabled];
      }, (ctx) => {
        const slot = create_slot(ctx[0].default, ctx, ctx[1], null);
        let el;
        let off = () => {};
        return {
          c() { el = element(tag); slot && slot.c(); },
          m(t, a) {
            insert(t, el, a);
            slot && slot.m(el, null);
            if (tag === 'button') off = listen(el, 'click', (e) => bubble.call(self, self, e));
          },
          p(c, dirty) {
            if (slot && slot.p && dirty[0] & 2) update_slot_base(slot, ctx[0].default, c, c[1], get_all_dirty_from_scope(c[1]), null);
          },
          i(l) { transition_in(slot, l); },
          o(l) { transition_out(slot, l); },
          d(d) { if (d) detach(el); off(); slot && slot.d(d); },
        };
      }, safe_not_equal, {});
    }
  };
}

const { writable } = await import('./svelte-store-stub.mjs');
const calls = [];
const A = 'a'.repeat(64), B = 'b'.repeat(64), C = 'c'.repeat(64), D = 'd'.repeat(64), E = 'e'.repeat(64);
const stageView = writable(null);
const handUp = writable(false);
const stageNote = writable('');
const notes = [];
let giveResult = '';
const stubs = {
  '../ui/Button.svelte': { default: slotted('button') },
  '../ui/Badge.svelte': { default: slotted('span') },
  '../ui/Avatar.svelte': { default: spyComponent('avatar') },
  '../ui/Icon.svelte': { default: spyComponent('icon') },
  './Icon.svelte': { default: spyComponent('icon') },
  'svelte/transition': { fade: () => ({ duration: 0 }) },
  '../../services/call.service.js': { callState: writable({ inCall: true }), callService: { notify: (m) => notes.push(m) } },
  '../../stores/peers.store.js': { peerName: writable((id) => 'n-' + id.slice(0, 2)), peerAvatar: writable(() => ''), colorFor: () => '#123456', initials: () => 'XX' },
  '../../stores/call.store.js': { peerInfo: writable({ room: 'r1', chatId: 'g:g1' }) },
  '../../stores/stage.store.js': {
    stageView, handUp, stageNote,
    raiseHand: async (up) => { calls.push(['hand', up]); return ''; },
    giveWord: async (p) => { calls.push(['give', p]); return giveResult; },
    takeWord: async (p) => { calls.push(['take', p]); return ''; },
    setStage: async (on) => { calls.push(['mode', on]); return ''; },
    removeMember: (p) => { calls.push(['remove', p]); },
  },
  '../../i18n/index.js': { t: writable((k, p = {}) => k + (p.count !== undefined ? ':' + p.count : '')) },
};
globalThis.__stub = (spec) => stubs[spec] || {};

const { default: StagePanel } = await import('../src/lib/components/call/StagePanel.svelte');

const settle = async () => { for (let i = 0; i < 8; i++) await Promise.resolve(); flush(); };
const dev = (a) => ({ account: a, devices: [a] });
const members = [A, B, C, D, E];
const view = (o = {}) => ({ mode: 'stage', epoch: 2, speakers: [B], hosts: [dev(A)], hands: [dev(C)], without: [dev(D)], host: false, speaker: false, waiting: false, unsigned: false, ...o });
const text = (el) => all(el, () => true).flatMap((e) => e.childNodes.filter((c) => c.nodeType === 3).map((c) => c.data)).join('|');
const buttons = (root) => byTag(root, 'button');
const labelled = (root, label) => buttons(root).filter((b) => text(b).includes(label));
const press = async (b) => { b.handlers.click[0]({ type: 'click' }); await settle(); };

afterEach(unmountAll);
beforeEach(() => { giveResult = ''; calls.length = 0; notes.length = 0; handUp.set(false); stageNote.set(''); stageView.set(null); });

async function show(v) {
  stageView.set(v);
  const m = mount(StagePanel, { members });
  await settle();
  return m;
}

test('a host sees the queue, the speakers, those without the stage, and the end button: each with its button', async () => {
  const m = await show(view({ host: true, speaker: true }));
  assert.equal(labelled(m.target, 'call.stage.give').length, 1, 'give the word to the hand that is up');
  assert.equal(labelled(m.target, 'call.stage.take').length, 1, 'take the word back from the one on the stage');
  assert.equal(labelled(m.target, 'call.stage.remove').length, 1, 'remove the member without the stage');
  assert.equal(labelled(m.target, 'call.stage.off').length, 1, 'end the stage');
  assert.equal(labelled(m.target, 'call.stage.raiseHand').length, 0, 'a host raises no hand');
});

test('a listener has the hand and none of the host controls, whatever the data carries', async () => {
  // the data names a hand and a member without the stage: a listener must not be handed the host's buttons for them
  const m = await show(view({ host: false }));
  const names = buttons(m.target).map((b) => text(b));
  assert.deepEqual(names.filter((n) => /call\.stage\.(give|take|remove|off|on)$/.test(n)), [], 'no host button');
  assert.equal(labelled(m.target, 'call.stage.raiseHand').length, 1);
  assert.ok(!text(m.target).includes('call.stage.handsEmpty') && !text(m.target).includes('call.stage.hands:'), 'no queue');
  assert.ok(!text(m.target).includes('call.stage.without'), 'no list of those without the stage');
});

test('a speaker that is not a host has no hand either', async () => {
  const m = await show(view({ host: false, speaker: true }));
  assert.equal(labelled(m.target, 'call.stage.raiseHand').length, 0);
  assert.equal(buttons(m.target).length, 0);
});

test('the presses ask the store for the right thing, with the right member', async () => {
  const m = await show(view({ host: true, speaker: true }));
  await press(labelled(m.target, 'call.stage.give')[0]);
  await press(labelled(m.target, 'call.stage.take')[0]);
  await press(labelled(m.target, 'call.stage.remove')[0]);
  await press(labelled(m.target, 'call.stage.off')[0]);
  assert.deepEqual(calls, [['give', C], ['take', B], ['remove', D], ['mode', false]]);
});

test('a host of a room that has no stage is offered to start one, and nothing else', async () => {
  const m = await show(view({ mode: 'open', host: true, speakers: [], hands: [], without: [] }));
  const bs = buttons(m.target);
  assert.equal(bs.length, 1);
  assert.ok(text(bs[0]).includes('call.stage.on'));
  await press(bs[0]);
  assert.deepEqual(calls, [['mode', true]]);
});

test('a listener of a room that has no stage sees no panel at all', async () => {
  const m = await show(view({ mode: 'open', host: false, speakers: [] }));
  assert.equal(buttons(m.target).length, 0);
  assert.equal(all(m.target, () => true).length, 1, 'nothing is drawn but the mount point');
});

test('a hand that is down is raised by the button, and the store is asked to raise it', async () => {
  const m = await show(view({ host: false }));
  assert.equal(labelled(m.target, 'call.stage.lowerHand').length, 0);
  await press(labelled(m.target, 'call.stage.raiseHand')[0]);
  assert.deepEqual(calls, [['hand', true]]);
});

test('a hand that is up is lowered by the same button, and the store is asked to lower it', async () => {
  handUp.set(true);
  const m = await show(view({ host: false }));
  assert.equal(labelled(m.target, 'call.stage.raiseHand').length, 0);
  assert.ok(text(m.target).includes('call.stage.handUp'), 'the person is told the hand is up');
  await press(labelled(m.target, 'call.stage.lowerHand')[0]);
  assert.deepEqual(calls, [['hand', false]]);
});

test('only people who are in the call are offered the word or removal', async () => {
  const m = await show(view({ host: true, hands: [dev(C), dev('9'.repeat(64))], without: [dev(D), dev('8'.repeat(64))] }));
  assert.equal(labelled(m.target, 'call.stage.give').length, 1);
  assert.equal(labelled(m.target, 'call.stage.remove').length, 1);
});

test('a refusal of the node is shown to the person as a notice', async () => {
  giveResult = 'refused';
  const m = await show(view({ host: true, speaker: true }));
  await press(labelled(m.target, 'call.stage.give')[0]);
  assert.deepEqual(notes, ['refused']);
});

test('a stage whose coordinator cannot sign says why it is mute', async () => {
  const m = await show(view({ host: true, unsigned: true }));
  assert.ok(text(m.target).includes('call.stage.coordinatorUnsigned'));
  unmountAll();
  const m2 = await show(view({ host: true, unsigned: false }));
  assert.ok(!text(m2.target).includes('call.stage.coordinatorUnsigned'));
});
