// The call service and the chats store are each several files: a test that reads their text reads all of them.
import { readFileSync, readdirSync } from 'node:fs';

const lib = new URL('../src/lib/', import.meta.url);

function family(folder, root, prefix) {
  const dir = new URL(folder, lib);
  const parts = readdirSync(dir).filter((f) => f.startsWith(prefix) && f.endsWith('.js')).sort();
  return [root, ...parts].map((f) => readFileSync(new URL(f, dir), 'utf8')).join('\n');
}

export const callSource = () => family('services/', 'call.service.js', 'call-');
export const chatsSource = () => family('stores/', 'chats.js', 'chats-');
