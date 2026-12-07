// A failure of the core crosses as "ef:<code>|<Russian text>" (pkg/api/v2api/errorcodes.go).
const MARK = /^ef:([a-z0-9-]+)\|/;

/**
 * The failure in the window's words: by its code, or the core's own text for a code the window does not know. A string
 * stays a string and an Error an Error; what has no code is returned as it is.
 */
export function worded(err, tr) {
  const raw = String(err?.message ?? err ?? '');
  const found = MARK.exec(raw);
  if (!found) return err;
  const key = 'coreerr.' + found[1];
  const own = tr(key);
  const text = own === key ? raw.slice(found[0].length) : own;
  return typeof err === 'string' ? text : Object.assign(new Error(text), { code: found[1] });
}
