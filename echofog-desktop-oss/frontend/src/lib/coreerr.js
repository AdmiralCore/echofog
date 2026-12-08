// A failure of the core crosses as "ef:<code>|<Russian text>" (pkg/api/v2api/errorcodes.go).
import words from './i18n/ns/coreerr.js';

const MARK = /^ef:([a-z0-9-]+)\|/;
// the numbers and times inside a text, in its order: they fill {a} and {b} of the words
const VALUES = /\d(?:[\d.: ]*\d)?/g;

function say(code, ru, tr) {
  const key = 'coreerr.' + code;
  const [a, b] = ru.match(VALUES) || [];
  const own = tr(key, { a, b });
  return own === key ? ru : own;
}

/**
 * A failure in the window's words: by its code, or the core's own text for a code the window does not know. A coded one
 * is returned as an Error that carries the code, so that the screens can tell it is a sentence for a person; what has
 * no code is returned as it is.
 */
export function worded(err, tr) {
  const raw = String(err?.message ?? err ?? '');
  const found = MARK.exec(raw);
  if (!found) return err;
  return Object.assign(new Error(say(found[1], raw.slice(found[0].length), tr)), { code: found[1] });
}

const literal = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
const known = Object.entries(words.ru).map(([key, ru]) => [
  key.slice('coreerr.'.length),
  new RegExp('^' + ru.split(/\{\w\}/).map(literal).join('[\\d.: ]+') + '$'),
]);

/** A text the core puts into a field of its answer (not a failure of a call), in the window's words. */
export function wordedText(text, tr) {
  const found = text && known.find(([, re]) => re.test(text));
  return found ? say(found[0], text, tr) : text;
}
