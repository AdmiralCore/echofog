import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import * as tones from '../src/lib/tones.js';
import chats from '../src/lib/i18n/ns/chats.js';

const src = (p) => readFileSync(new URL('../src/lib/' + p, import.meta.url), 'utf8');
const doc = (p) => readFileSync(new URL('../../../docs/protocol/v2/' + p, import.meta.url), 'utf8');

// The fixes of the acceptance of MSG-TONE-1 (reports/MSG-TONE-1-accept.md, findings 1-6).

test('the composer does not take the tone back before the message is sent', () => {
  const composer = src('features/chat/Composer.svelte');
  const submit = composer.slice(composer.indexOf('function submit()'), composer.indexOf('function keydown'));
  assert.doesNotMatch(submit, /tone\s*=\s*''/, 'the tone stays while the send is on its way');
  assert.match(submit, /outgoing\(/, 'the text and the tone are read by one rule');
  assert.match(composer, /export function resetTone\(\)/, 'the chat takes the tone back when the send is done');
});

test('the tone is taken back after a successful send and when the chat changes', () => {
  const conv = src('views/Conversation.svelte');
  const send = conv.slice(conv.indexOf('async function submit'), conv.indexOf('function startReply'));
  assert.match(send, /if \(ok\)[^]*?composer\?\.resetTone\(\)/, 'only a sent message takes the tone');
  const switching = conv.slice(conv.indexOf('function switchTo'), conv.indexOf('onDestroy(() => keepDraft'));
  assert.match(switching, /composer\?\.resetTone\(\)/, 'a tone does not follow into another chat');
});

test('a drawing caption goes through the same quick input as a message', () => {
  assert.equal(typeof tones.drawingCaption, 'function', 'the caption is parsed, not sent raw');
  assert.deepEqual(tones.drawingCaption('!! рисунок', 'love', 'Рисунок'), { caption: 'рисунок', tone: 'shout' });
  assert.deepEqual(tones.drawingCaption('.. тихо', '', 'Рисунок'), { caption: 'тихо', tone: 'whisper' });
  assert.deepEqual(tones.drawingCaption('  ', 'joy', 'Рисунок'), { caption: 'Рисунок', tone: 'joy' });
  assert.deepEqual(tones.drawingCaption('подпись', 'opera', 'Рисунок'), { caption: 'подпись', tone: '' });
  assert.match(src('features/chat/Composer.svelte'), /drawingCaption\(/, 'the drawing path shares the parsing');
});

test('the quick input wins over the menu, the menu applies when no prefix is typed', () => {
  assert.equal(typeof tones.outgoing, 'function');
  assert.deepEqual(tones.outgoing('!! привет', 'love'), { text: 'привет', tone: 'shout' });
  assert.deepEqual(tones.outgoing('привет', 'joy'), { text: 'привет', tone: 'joy' });
  assert.deepEqual(tones.outgoing('!!', 'joy'), { text: '!!', tone: 'joy' });
  assert.deepEqual(tones.outgoing('привет', 'opera'), { text: 'привет', tone: '' });
});

test('a submit detail is read the same way in both composers', () => {
  assert.equal(typeof tones.submitDetail, 'function');
  assert.deepEqual(tones.submitDetail({ text: '  привет ', metadata: '{"tone":"joy"}' }, 'fallback'),
    { text: 'привет', metadata: '{"tone":"joy"}' });
  assert.deepEqual(tones.submitDetail(undefined, '  привет '), { text: 'привет', metadata: '' });
  assert.deepEqual(tones.submitDetail({}, 'x'), { text: 'x', metadata: '' });
  for (const f of ['views/Conversation.svelte', 'features/chat/ThreadPanel.svelte']) {
    assert.match(src(f), /submitDetail\(/, f);
  }
});

test('the spec places the tone list where the client has it', () => {
  const spec = doc('tones.md');
  assert.doesNotMatch(spec, /at the send button/, 'the client has a separate button next to send');
  assert.match(spec, /next to the send button/);
});

test('the dead tone hint key is gone from both languages', () => {
  for (const lang of ['en', 'ru']) assert.equal(chats[lang]['chats.tone.hint'], undefined, lang);
});

test('cry drips on the letters and does not move the block', () => {
  const bubble = src('features/chat/MessageBubble.svelte');
  const keyframes = bubble.slice(bubble.indexOf('@keyframes tone-cry'), bubble.indexOf('@keyframes tone-sad'));
  assert.match(keyframes, /text-shadow/, 'the drip is painted in the letters');
  assert.doesNotMatch(keyframes, /transform/, 'the block itself does not move');
});
