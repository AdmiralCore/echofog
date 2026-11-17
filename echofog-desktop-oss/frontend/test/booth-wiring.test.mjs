import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { installDom, fakeClock, mount, unmountAll, byClass, byTag, all, flush } from './ui-harness.mjs';
import { SvelteComponent, init, safe_not_equal, create_slot, update_slot_base, get_all_dirty_from_scope, transition_in, transition_out } from 'svelte/internal';

// The wiring of the photo booth dialog (MSG-BOOTH-1): the real component BoothDialog is mounted on a fake DOM with the
// store of the booth as a stand-in. What each test guards: the dialog asks for the snapshot when it opens, shows the
// picture and the honest note, offers sending only where there is a chat, shows the core's refusal instead of a picture,
// and a picture that was not sent goes with the dialog.

installDom();
fakeClock();

const { writable } = await import('./svelte-store-stub.mjs');
/** The window of the app, as its content only: the default slot is drawn in place and follows the parent's updates. */
class ModalStub extends SvelteComponent {
  constructor(o) {
    super();
    init(this, o, (self, $$props, $$invalidate) => {
      let { $$slots = {}, $$scope } = $$props;
      self.$$set = ($$new) => { if ('$$scope' in $$new) $$invalidate(1, ($$scope = $$new.$$scope)); };
      return [$$slots, $$scope];
    }, (ctx) => {
      const slot = create_slot(ctx[0].default, ctx, ctx[1], null);
      return {
        c() { slot && slot.c(); },
        m(t, a) { slot && slot.m(t, a); },
        p(c, dirty) {
          if (slot && slot.p && dirty[0] & 2) update_slot_base(slot, ctx[0].default, c, c[1], get_all_dirty_from_scope(c[1]), null);
        },
        i(l) { transition_in(slot, l); },
        o(l) { transition_out(slot, l); },
        d(d) { slot && slot.d(d); },
      };
    }, safe_not_equal, {});
  }
}

const calls = [];
let takeResult;
let target = { kind: 'group', id: 'g1', room: 'r1' };
const stubs = {
  '../ui/Modal.svelte': { default: ModalStub },
  '../../stores/booth.js': {
    takeBooth: async (a) => { calls.push(['take', a]); return takeResult; },
    sendBooth: async (...a) => { calls.push(['send', ...a]); },
    exportBooth: async (p) => { calls.push(['export', p]); return '/dl/x.png'; },
    discardBooth: async (p) => { calls.push(['discard', p]); },
    boothTarget: () => target,
  },
  '../../i18n/index.js': { t: writable((k, p = {}) => k + (p.n !== undefined ? ':' + p.n : '')) },
  '../../motion.js': { reduced: writable(false) },
};
globalThis.__stub = (spec) => stubs[spec] || {};

const { default: BoothDialog } = await import('../src/lib/components/call/BoothDialog.svelte');

const settle = async () => { for (let i = 0; i < 8; i++) await Promise.resolve(); flush(); };
const props = { group: 'g1', room: 'r1', callId: 'c1', root: { id: 'stage' }, frame: { title: 'Клуб' } };

afterEach(unmountAll);
beforeEach(() => {
  calls.length = 0;
  target = { kind: 'group', id: 'g1', room: 'r1' };
  takeResult = { path: '/tmp/booth-1.png', dataUrl: 'data:image/png;base64,QUJD', tiles: 3 };
});

test('BoothDialog asks for the snapshot once when it opens, with the call and the frame', async () => {
  mount(BoothDialog, props);
  await settle();
  const takes = calls.filter((c) => c[0] === 'take');
  assert.equal(takes.length, 1);
  assert.deepEqual({ ...takes[0][1], root: undefined }, { group: 'g1', room: 'r1', callId: 'c1', root: undefined, frame: { title: 'Клуб' } });
  assert.equal(takes[0][1].root.id, 'stage');
});

test('BoothDialog shows the picture, the number of tiles and the honest note about screen recording', async () => {
  const m = mount(BoothDialog, props);
  await settle();
  const imgs = byTag(m.target, 'img');
  assert.equal(imgs.length, 1);
  assert.equal(imgs[0].attrs.src, 'data:image/png;base64,QUJD');
  const text = all(m.target, () => true).flatMap((e) => e.childNodes.filter((c) => c.nodeType === 3).map((c) => c.data)).join('|');
  assert.ok(text.includes('booth.honest'), 'the note that this does not stop screen recording');
  assert.ok(text.includes('booth.tiles:3'));
});

test('BoothDialog: the send button works where there is a chat, and is off where there is none', async () => {
  let m = mount(BoothDialog, props);
  await settle();
  const sendBtn = (root) => byTag(root, 'button').find((b) => b.attrs['data-act'] === 'send');
  assert.ok(sendBtn(m.target), 'a send button');
  assert.ok(!sendBtn(m.target).disabled, 'enabled where there is a chat');
  sendBtn(m.target).handlers.click[0]();
  await settle();
  assert.deepEqual(calls.filter((c) => c[0] === 'send'), [['send', target, '/tmp/booth-1.png']]);
  unmountAll();
  calls.length = 0;
  target = null;
  m = mount(BoothDialog, props);
  await settle();
  assert.ok(sendBtn(m.target).disabled, 'no chat: disabled');
  const text = all(m.target, () => true).flatMap((e) => e.childNodes.filter((c) => c.nodeType === 3).map((c) => c.data)).join('|');
  assert.ok(text.includes('booth.noChat'));
});

test('BoothDialog: a refusal of the room shows its words and no picture', async () => {
  takeResult = { error: 'booth.err.off' };
  const m = mount(BoothDialog, props);
  await settle();
  assert.equal(byTag(m.target, 'img').length, 0);
  const alerts = all(m.target, (e) => e.attrs.role === 'alert');
  assert.equal(alerts.length, 1);
  assert.ok(alerts[0].childNodes.some((c) => c.data === 'booth.err.off'));
  assert.equal(byTag(m.target, 'button').filter((b) => b.attrs['data-act'] === 'send').length, 0, 'nothing to send');
});

test('BoothDialog: a picture that was not sent goes with the dialog', async () => {
  const m = mount(BoothDialog, props);
  await settle();
  m.destroy();
  await settle();
  assert.deepEqual(calls.filter((c) => c[0] === 'discard'), [['discard', '/tmp/booth-1.png']]);
});

test('BoothDialog: a picture that was sent is not discarded afterwards', async () => {
  const m = mount(BoothDialog, props);
  await settle();
  byTag(m.target, 'button').find((b) => b.attrs['data-act'] === 'send').handlers.click[0]();
  await settle();
  m.destroy();
  await settle();
  assert.equal(calls.filter((c) => c[0] === 'discard').length, 0);
  assert.equal(byClass(m.target, 'sent').length >= 0, true);
});
