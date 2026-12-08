// What a failed call says to a person: a short translated line, never the core's raw text.
// The core writes technical messages ("app: ...", "node: ..."); only messages it wrote for people
// (a Russian sentence) are shown as they are.

const NOT_BUILT = /not built|не собран|calls are off/i;
const BUSY = /already in a call/i;
// api.js has already put the core's "not built" into plain words and marked it
const notBuilt = (err, raw) => err?.code === 'v2-not-built' || NOT_BUILT.test(raw);

/** A translated line for a failed call. tr is the i18n lookup. */
export function callErrorMessage(err, tr) {
    const raw = (err && (err.message || String(err))) || '';
    if (notBuilt(err, raw)) return tr('call.err.unavailable');
    if (BUSY.test(raw)) return tr('call.err.busy');
    // A message the core wrote for people: coded, or a Russian sentence, kept as it is.
    if (err?.code || /^[А-Яа-яЁё]/.test(raw)) return raw;
    return tr('call.err.failed');
}

/** A translated line for a failed screen share or watched stream: what went wrong, in a word. */
export function streamErrorMessage(err, tr, fallback = 'call.err.streamFailed') {
    const raw = (err && (err.message || String(err))) || '';
    if (notBuilt(err, raw)) return tr('call.err.unavailable');
    if (/insufficient upload|upload bandwidth is too low|needs \d+ kbps/i.test(raw)) return tr('call.err.streamUpload');
    if (/not in a call|not in call/i.test(raw)) return tr('call.err.notInCall');
    if (/no local stream|stream .*not (found|registered)|no stream/i.test(raw)) return tr('call.err.streamGone');
    // A message the core wrote for people: coded, or a Russian sentence, kept as it is.
    if (err?.code || /^[А-Яа-яЁё]/.test(raw)) return raw;
    return tr(fallback);
}
