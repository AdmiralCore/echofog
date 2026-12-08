import { chatsSource } from './source.mjs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import chats from '../src/lib/i18n/ns/chats.js';

// The name and the description of a space: whoever may manage the group changes them in the space
// settings, and every member sees them (the chat row comes from the core).
const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8').replace(/\r\n/g, '\n');
const store = chatsSource();
const info = read('../src/lib/features/chat/ChatInfo.svelte');
const mock = read('../src/lib/dev/mock.js');
const bindings = read('../wailsjs/go/main/App.js');
const dts = read('../wailsjs/go/main/App.d.ts');
const models = read('../wailsjs/go/models.ts');
const desktop = read('../../app_groups.go');

test('the chat row carries the description of a space', () => {
  assert.match(store, /description: group \? d\.description \|\| '' : ''/, 'rowOf reads ConversationDTO.description');
});

test('the space settings show the description to everybody', () => {
  assert.match(info, /\{#if group && conv\.description\}/);
  assert.match(info, /class="desc[^"]*"[^>]*>\{conv\.description\}</, 'as text, never as markup');
});

test('the form to rename is offered only with the right of the core', () => {
  assert.match(info, /\{#if group && conv\.can\.info\}/, 'conv.can.info, not the right to manage channels');
  assert.match(info, /maxlength="64"/, 'the name limit of the core');
  assert.match(info, /maxlength="256"/, 'the description limit of the core');
});

test('the bindings, the models, the mock and the desktop side carry the call', () => {
  assert.match(bindings, /export function SaveSpaceMeta\(arg1, arg2, arg3\)/);
  assert.match(dts, /export function SaveSpaceMeta\(arg1:string,arg2:string,arg3:string\):Promise<void>;/);
  assert.match(models, /this\.description = source\["description"\];\n\s+this\.peerId|this\.name = source\["name"\];\n\s+this\.description = source\["description"\];/, 'ConversationDTO keeps the description');
  assert.match(models, /this\.info = source\["info"\];/, 'ConvCan keeps the right');
  assert.match(mock, /SaveSpaceMeta:/);
  assert.match(desktop, /func \(a \*App\) SaveSpaceMeta\(groupID, title, description string\) error/);
});

test('the texts exist in English and Russian', () => {
  const keys = ['chats.meta.edit', 'chats.meta.name', 'chats.meta.description', 'chats.meta.save', 'chats.meta.note'];
  for (const lang of ['en', 'ru']) {
    for (const k of keys) assert.ok(chats[lang][k], `${lang} ${k}`);
  }
});

// The record is the whole value: a field the person did not touch goes as it is now, so saving a
// description does not undo a rename made meanwhile by somebody else.
test('an untouched field keeps what it has now', () => {
  assert.match(info, /was: \{ name: conv\.name, description: conv\.description \|\| '' \}/);
  assert.match(info, /const name = d\.name === d\.was\.name \? conv\.name : d\.name;/);
  assert.match(info, /const description = d\.description === d\.was\.description \? conv\.description \|\| '' : d\.description;/);
  assert.match(info, /App\.SaveSpaceMeta\(conv\.groupId, name, description\)/);
});
