// The ID of a call is its secret: a log line holds the fingerprint the core makes of it (CallTag), the same the core
// writes itself, so the lines of both meet. No core or no answer: no fingerprint, never the ID.
export async function callTag(app, id) {
  try { return (await app?.CallTag?.(String(id || ''))) || ''; } catch (_) { return ''; }
}
