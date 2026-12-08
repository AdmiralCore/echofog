import { chatsSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

// Every allowance of v2PendingCallsAllowed (pkg/api/node/backends_v2_pending_guard_test.go) names a
// case of this file as its proof. A case must really show that the control is inactive on
// protocol 2, or that the screen is not mounted there — not just say so in its title.

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');

const PROXY = src('views/Proxy.svelte');
const PROXY_SCRIPT = PROXY.slice(0, PROXY.indexOf('</script>'));
const SETTINGS = src('views/Settings.svelte');
const CONVERSATION = src('views/Conversation.svelte');
const GUARD = src('components/GuardCard.svelte');
const CALL_CONTROLS = src('components/call/CallControls.svelte');
const CALL_BADGE = src('components/call/CallPathBadge.svelte');
const CALL_PANEL = src('components/call/CallPathPanel.svelte');
const RELAY = src('components/RelayCard.svelte');
const SITE_CHECK = src('components/SiteCheck.svelte');
const OPEN_LINK = src('components/OpenLink.svelte');
const CHATS = chatsSource();
const REQUEST_BAR = src('features/chat/RequestBar.svelte');
const PROFILE = src('features/chat/ContactProfile.svelte');
const CHATS_TEXT = src('i18n/ns/chats.js');

// A handler of the VPN screen: `const <name> = …` at the top level of the script.
function handler(name) {
  const at = PROXY_SCRIPT.indexOf('  const ' + name + ' = ');
  assert.ok(at >= 0, name + ' is declared on the VPN screen');
  const next = PROXY_SCRIPT.indexOf('\n  const ', at + 1);
  return PROXY_SCRIPT.slice(at, next < 0 ? PROXY_SCRIPT.length : next);
}

// protocol 2 has a free sharing of its own (T10.9, EXIT-SHARE-1): the action starts and stops it on
// both protocols, and the button is not disabled.
test('protocol 2: the sharing action starts sharing, with no v1 gate', () => {
  const share = handler('share');
  assert.ok(!share.includes('= v1only('), 'the share action is not v1-only');
  assert.ok(share.includes('App.StartSharing('), 'it starts sharing');
  assert.doesNotMatch(PROXY, /disabled=\{v2\} title=\{v2 \? \$t\('proxy\.share\.notYetV2'\)/, 'the share button is not disabled on protocol 2');
});

test('protocol 2: the sharing action stops sharing, with no v1 gate', () => {
  const share = handler('share');
  assert.ok(!share.includes('= v1only('), 'the share action is not v1-only');
  assert.ok(share.includes('App.StopSharing('), 'it stops sharing');
  assert.doesNotMatch(PROXY, /disabled=\{v2\} title=\{v2 \? \$t\('proxy\.share\.notYetV2'\)/, 'the share button is not disabled on protocol 2');
});

test('protocol 2: MeasureUploadCapacity is not called from the share action', () => {
  const measure = handler('measure');
  assert.ok(measure.includes('= v1only('), 'the measure action is v1-only');
  assert.ok(measure.includes('App.MeasureUploadCapacity('), 'it still measures on protocol 1');
});

test('protocol 2: SetVPNAutoSwitch is not called from the auto-switch control', () => {
  const act = handler('setAutoSwitch');
  assert.ok(act.includes('= v1only('), 'the auto-switch action is v1-only');
  assert.ok(act.includes('App.SetVPNAutoSwitch('), 'it still switches on protocol 1');
  assert.match(PROXY, /\{#if !v2\}[\s\S]{0,400}?label=\{\$t\('proxy\.autoSwitch'\)\}/, 'the toggle is not drawn on protocol 2');
});

test('protocol 2: SetExitFreePeers is not called from the free peers list', () => {
  const free = handler('setFreePeers');
  assert.ok(free.includes('= v1only('), 'the free peers action is v1-only');
  assert.ok(free.includes('App.SetExitFreePeers('), 'it still sets them on protocol 1');
  assert.match(PROXY, /\{#if !v2\}<div class="sub">[\s\S]{0,400}?<PeerList /, 'the list is not drawn on protocol 2');
});

test('protocol 2: ProbeExitNode is not called from the exit test button', () => {
  const probe = handler('probe');
  assert.ok(probe.includes('= v1only('), 'the probe action is v1-only');
  assert.ok(probe.includes('App.ProbeExitNode('), 'it still probes on protocol 1');
  assert.match(PROXY, /\{#if !v2\}<Button size="sm" variant="ghost" on:click=\{\(ev\) => \{ ev\.stopPropagation\(\); probe\(e\.peerId\);/, 'the test button is not drawn on protocol 2');
});

test('protocol 2: PayExit, SetPayAsset and SetAutoPay stay behind the pay block', () => {
  assert.match(PROXY, /\{#if !v2 && vpn\.running && pay\.active && Number\(pay\.pricePerGb\) > 0\}/, 'the pay block is not drawn on protocol 2');
  for (const [name, method] of [['payNow', 'PayExit'], ['setAsset', 'SetPayAsset'], ['saveAutoPay', 'SetAutoPay']]) {
    const fn = handler(name);
    assert.ok(fn.includes('= v1only('), name + ' is v1-only');
    assert.ok(fn.includes('App.' + method + '('), name + ' still calls ' + method + ' on protocol 1');
  }
});

test('protocol 2: GetSharingStatus is asked in refresh', () => {
  const refresh = PROXY_SCRIPT.slice(PROXY_SCRIPT.indexOf('async function refresh()'), PROXY_SCRIPT.indexOf('async function loadHistory()'));
  assert.match(refresh, /sharing = await App\.GetSharingStatus\(\)/, 'the sharing state is asked on both protocols');
  assert.doesNotMatch(refresh, /if \(!v2\) \{[\s\S]{0,200}?GetSharingStatus/, 'the v2 sharing state is not skipped');
});

test('protocol 2: GetExitPayment is not asked in refreshPay', () => {
  const pay = PROXY_SCRIPT.slice(PROXY_SCRIPT.indexOf('async function refreshPay()'), PROXY_SCRIPT.indexOf('async function loadExits('));
  assert.ok(pay.includes('if (v2) return;'), 'refreshPay stops on protocol 2');
  assert.ok(pay.includes('App.GetExitPayment('), 'it still asks on protocol 1');
});

test('protocol 2: RefreshExitNodes is not called from the exit scan', () => {
  const scan = PROXY_SCRIPT.slice(PROXY_SCRIPT.indexOf('async function loadExits('), PROXY_SCRIPT.indexOf('const connect ='));
  assert.match(scan, /if \(rescan && \$showPaid\) await App\.RefreshExitNodes\(\)/, 'the v1 scan runs only when the protocol is known to be 1');
});

// the site check dialog is a v1 screen: neither its button nor the dialog itself is on protocol 2
test('protocol 2: SiteCheck is not mounted, so CheckSites, GetSiteLists, GetProbeDomains, SetProbeDomains and SetCustomSites are not called', () => {
  assert.match(PROXY, /\{#if !v2\}<Button icon="globe" on:click=\{\(\) => \(checkingSites = true\)\}/, 'the check-sites button is not drawn on protocol 2');
  assert.match(PROXY, /\{#if checkingSites && !v2\}/, 'the dialog is not mounted on protocol 2');
  for (const m of ['CheckSites', 'GetSiteLists', 'GetProbeDomains', 'SetProbeDomains', 'SetCustomSites']) {
    assert.ok(SITE_CHECK.includes('App.' + m + '('), 'the dialog still calls ' + m + ' on protocol 1');
  }
});

test('protocol 2: RelayCard is not mounted, so GetRelayStatus, SetRelaySettings and AddRelay are not called', () => {
  assert.match(PROXY, /\{#if !v2\}<RelayCard \{contacts\} \/>\{\/if\}/, 'the relay card is not mounted on protocol 2');
  for (const m of ['GetRelayStatus', 'SetRelaySettings', 'AddRelay']) {
    assert.ok(RELAY.includes('App.' + m + '('), 'the card still calls ' + m + ' on protocol 1');
  }
});

// the call screens read the protocol before they offer a v1-only action: until the answer is known
// they stay shut, and a refusal is never remembered as "version 1"
test('protocol 2: SetGuardMode, PinGuard and UnpinGuard stay inactive', () => {
  // protocol 2 has no guard mode yet: the whole card is left out of the settings, and of their search
  assert.match(SETTINGS, /\{#if !\$isV2 && shown\('guard'\)\}<div id="s-guard"><GuardCard \/><\/div>\{\/if\}/, 'the guard card is not mounted on protocol 2');
  assert.match(SETTINGS, /hits = new Set\(SECTIONS\.filter\(\(x\) => !\(\$isV2 && x\.v1\)/, 'the search does not count it on protocol 2');
  assert.match(SETTINGS, /\{ id: 'guard', g: 'network', kw: \['guard\.title'\], v1: true \}/, 'the section is marked v1 only');
  assert.match(GUARD, /disabled=\{busy \|\| !v1\}/, 'the mode buttons are disabled unless the core is protocol 1');
  assert.match(GUARD, /disabled=\{pinBusy \|\| !v1\}/, 'the pin controls are disabled unless the core is protocol 1');
  assert.match(GUARD, /if \(busy \|\| !v1/, 'the mode action refuses unless the core is protocol 1');
  assert.match(GUARD, /if \(pinBusy \|\| !v1/, 'the pin actions refuse unless the core is protocol 1');
  for (const m of ['SetGuardMode', 'PinGuard', 'UnpinGuard']) {
    assert.ok(GUARD.includes('App.' + m + '('), 'the card still calls ' + m + ' on protocol 1');
  }
});

test('protocol 2: MeasureUploadCapacity is not called from the call controls', () => {
  assert.match(CALL_CONTROLS, /if \(!v1\) return;/, 'the measurement refuses unless the core is protocol 1');
  assert.match(CALL_CONTROLS, /disabled=\{measuring \|\| !v1\}/, 'the measure button is disabled unless the core is protocol 1');
  assert.ok(CALL_CONTROLS.includes('App.MeasureUploadCapacity('), 'it still measures on protocol 1');
});

test('protocol 2: the path badge asks GetCallPath like on protocol 1', () => {
  assert.ok(CALL_BADGE.includes('App.GetCallPath('), 'the badge asks for the path');
  assert.ok(!CALL_BADGE.includes('protocolRunning'), 'it no longer hides the path from protocol 2');
  assert.match(CALL_BADGE, /\{#if badge\}/, 'the badge is drawn when there is a path to show');
});

test('protocol 2: GetCallRelays is asked, SwitchCallRelay and AddRelay are not called from the path panel', () => {
  assert.ok(CALL_PANEL.includes('App.GetCallRelays('), 'the panel asks for the relays on both protocols');
  assert.match(CALL_PANEL, /\{#if !v1\}/, 'protocol 2 gets a note instead of the v1 relay choice');
  assert.match(CALL_PANEL, /\{#if v1 && path\.relayed\}/, 'the switch button stays on protocol 1');
  assert.match(CALL_PANEL, /callpath\.v2SwitchLater/, 'protocol 2 says the choice comes in the next part');
  for (const m of ['SwitchCallRelay', 'AddRelay']) {
    assert.ok(CALL_PANEL.includes('App.' + m + '('), 'the panel still calls ' + m + ' on protocol 1');
  }
});

// The bootstrap card is the protocol 2 list itself (v2_bootstrap.go answers GetBootstrapNodes,
// AddBootstrapNode and RemoveBootstrapNode), so it is drawn; the core's "not built" — the state
// before the v2 stack is up — never reaches the screen as raw text.
test('BootstrapCard shows the v2 list and never the raw "not built"', () => {
  const boot = src('components/BootstrapCard.svelte');
  assert.match(boot, /st\.protocol === 2/, 'the card knows protocol 2');
  assert.match(boot, /boot\.builtIn/, 'it draws the signed built-in list');
  assert.match(boot, /function bootError/, 'it translates its own errors');
  assert.equal((boot.match(/error = errText\(err\)/g) || []).length, 0, 'no raw core text reaches the card');
  assert.match(SETTINGS, /\{#if shown\('boot'\)\}<div id="s-boot"><BootstrapCard \/><\/div>\{\/if\}/, 'settings still mount it');
});

// V2-STUBS-REST-1: a stranger's message waits as a request on protocol 2 too, so the bar is mounted
// there, with Block: it closes the request.
test('protocol 2: a message request has Accept, Remove and Block', () => {
  assert.match(CONVERSATION, /\{#if conv\.kind === 'direct'\}<RequestBar \{conv\} \/>\{\/if\}/, 'the request bar is mounted on both protocols');
  assert.match(REQUEST_BAR, /acceptRequest\(conv, name\)/);
  assert.match(REQUEST_BAR, /dismissRequest\(conv\)/);
  assert.match(REQUEST_BAR, /\{:else if conv\.request && \(!\$isV2 \|\| conv\.asks\)\}/, 'protocol 2 draws it only while a request waits');
  assert.match(CHATS, /asks: !!d\.asks/, 'the row keeps what the core says');
  assert.match(REQUEST_BAR, /\n\s*<button class="danger small" on:click=\{block\}/, 'the block button is drawn on both protocols');
  assert.match(REQUEST_BAR, /run\(\(\) => blockRequest\(conv\)\)/);
  const block = CHATS.slice(CHATS.indexOf('export async function blockRequest'), CHATS.indexOf('export async function unblockPeer'));
  assert.match(block, /App\.BlockPeer\(conv\.peerId\);\s*closeOpen\(\);\s*await loadChats\(\)/, 'the request is closed');
  assert.match(REQUEST_BAR, /\$isV2 \? 'chats\.requestNoteV2' : 'chats\.requestNote'/, 'protocol 2 says to accept before answering');
  const accept = CHATS.slice(CHATS.indexOf('export async function acceptRequest'), CHATS.indexOf('export async function dismissRequest'));
  assert.ok(accept.includes('await loadChats()'), 'the rights of the chat are read again: the composer opens');
});

// accepting lets the other person do more than write: the bar says so before the choice
test('protocol 2: the request note says what accepting allows', () => {
  const ru = CHATS_TEXT.slice(CHATS_TEXT.lastIndexOf("'chats.requestNoteV2'"));
  const [line] = ru.split(String.fromCharCode(10));
  assert.match(line, /звонить/);
  assert.match(line, /файлы/);
});

test('protocol 2: the contact profile offers Block to somebody who is not a contact too', () => {
  assert.match(PROFILE, /\{:else\}\s*<button class="danger with-icon wide" on:click=\{block\}/, 'block is always offered');
});

// api.js replaces the raw text, so a screen cannot tell the case by it any more
test('no screen of protocol 2 matches on the raw "not built" text', () => {
  for (const [name, text] of [['Conversation', CONVERSATION], ['BootstrapCard', src('components/BootstrapCard.svelte')]]) {
    assert.ok(!text.includes('/not built|не собран/'), name);
  }
});

// The link dialog is mounted for both protocols, but adding a relay is a v1 action: on protocol 2
// the button is not drawn, a neutral note says why, and a stale click does not reach the core.
test('protocol 2: the link dialog hides AddRelay', () => {
  assert.match(OPEN_LINK, /import \{ showPaid \} from '\.\.\/stores\/protocol\.js'/, 'the dialog reads the protocol');
  assert.match(OPEN_LINK, /\{#if \$showPaid\}[\s\S]{0,300}?on:click=\{addRelay\}/, 'the add-relay button is drawn only when the protocol is known to be 1');
  assert.match(OPEN_LINK, /const addRelay = \(\) => \(\$showPaid \?/, 'a stale click does not reach the core on protocol 2');
  assert.ok(OPEN_LINK.includes('App.AddRelay('), 'it still adds relays on protocol 1');
  assert.match(OPEN_LINK, /links\.relayUnavailableV2/, 'a neutral note says why the button is absent');
});

// The protocol is read once, but a refusal is not an answer: the next caller asks again instead of
// leaving the v1-only screens open for the rest of the session.
test('protocolRunning does not remember a refusal', async () => {
  const { onceAnswer } = await import('../src/lib/components/call/protocol-once.js');
  let calls = 0;
  const read = async () => {
    calls += 1;
    if (calls === 1) throw new Error('the node is still starting');
    return { running: 2 };
  };
  const protocolRunning = onceAnswer(read);
  assert.equal(await protocolRunning(), 0, 'a refusal is not an answer');
  assert.equal(await protocolRunning(), 2, 'the second read asks again');
  assert.equal(calls, 2, 'the refusal was not cached');
});
