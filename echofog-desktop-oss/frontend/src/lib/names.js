// User names (docs/protocol/v2/names.md): what the window may decide by itself. The core makes every request and
// every check of a record; here are the rules of typing a name and the words for what the core answers.

export const MIN_NAME = 3;
export const MAX_NAME = 32;
export const MAX_FOUND = 20;

const RESERVED = ['echofog', 'admin', 'administrator', 'root', 'system', 'support', 'help', 'security', 'official',
  'moderator', 'team', 'staff', 'abuse', 'info', 'server', 'names', 'null'];

/** The form two names are compared by, so that look-alikes are one (section 2). */
export const skeleton = (name) =>
  name.replace(/_/g, '').replace(/0/g, 'o').replace(/[1i]/g, 'l').replace(/rn/g, 'm').replace(/vv/g, 'w');

const typed = (input) => String(input || '').trim().replace(/^@/, '').toLowerCase();

function formError(name) {
  if (!name) return 'empty';
  if (!/^[a-z0-9_]+$/.test(name)) return 'chars';
  if (!/^[a-z]/.test(name)) return 'start';
  if (name.length < MIN_NAME) return 'short';
  if (name.length > MAX_NAME) return 'long';
  if (name.endsWith('_')) return 'end';
  if (name.includes('__')) return 'double';
  return '';
}

/** checkName(input): { name, error } where error is '' or the reason the name cannot be claimed. */
export function checkName(input) {
  const name = typed(input);
  let error = formError(name);
  if (!error) {
    const sk = skeleton(name);
    if (sk.startsWith(skeleton('echofog')) || RESERVED.some((r) => skeleton(r) === sk)) error = 'reserved';
  }
  return { name, error };
}

/** searchQuery(input): an '@name' is looked up as typed, anything else of 3 characters or more is a prefix. */
export function searchQuery(input) {
  const raw = String(input || '').trim();
  const text = typed(raw);
  if (text && !/^[a-z0-9_]+$/.test(text)) return { kind: 'bad', text };
  if (text.length < MIN_NAME) return { kind: 'short', text };
  return { kind: raw.startsWith('@') ? 'exact' : 'prefix', text };
}

const OUTCOMES = ['taken', 'reserved', 'bad-name', 'too-soon', 'puzzle', 'rate', 'stale', 'invalid', 'queued', 'unavailable', 'no-relay', 'too-hard', 'names-needs-hidden'];
// the change is kept and sent again by itself
const WAITS = ['queued', 'unavailable', 'rate'];

/** claimOutcome(answer): the line to show for what the core answered to a claim ('' when it was taken). */
export function claimOutcome(answer) {
  const status = answer?.status || '';
  if (status === 'ok') return { key: '', waits: false };
  return { key: OUTCOMES.includes(status) ? 'names.err.' + status : 'names.err.other', waits: WAITS.includes(status) };
}

/** Whether an answer to a search says nothing about the name: the server is busy or silent. */
export const retryLater = (status) => ['rate', 'puzzle', 'unavailable', 'too-hard'].includes(status);

// a search is not sent again by itself, so none of these promises that it will be
const SEARCH_NOTES = {
  'not-found': 'names.search.none',
  rate: 'names.search.busy',
  unavailable: 'names.search.unavailable',
  'no-relay': 'names.err.no-relay',
  'too-hard': 'names.err.too-hard',
  stale: 'names.err.stale',
  invalid: 'names.err.invalid',
  reserved: 'names.err.reserved',
  'bad-name': 'names.err.bad-name',
};

/** The line for an answer to a search or an addition: only 'not-found' says that nobody was found. */
export function searchNote(status) {
  if (status === 'ok') return '';
  return SEARCH_NOTES[status] || 'names.search.failed';
}

/** Registration needs a good name and a choice made: findable is null until the person chooses. */
export const canRegister = (input, findable) => !checkName(input).error && typeof findable === 'boolean';

/** The line of a contact's card, or null when no name of it is known. */
export function markLine(c) {
  if (!c?.name || (!c.moved && !c.checked)) return null;
  return { key: c.moved ? 'names.card.moved' : 'names.card.confirmed', name: c.name, at: c.checked || 0 };
}
