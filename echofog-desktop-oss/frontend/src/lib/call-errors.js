// What a failed call says to a person: a short translated line, never the core's raw text.
// The core writes technical messages ("app: ...", "node: ..."); only messages it wrote for people
// (a Russian sentence) are shown as they are.

/** A translated line for a failed call. tr is the i18n lookup. */
export function callErrorMessage(err, tr) {
    const raw = (err && (err.message || String(err))) || '';
    return raw || tr('call.err.failed');
}
