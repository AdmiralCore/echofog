// What the screens of a call do differently in the Android app: the phone rings and asks by itself (the host), the
// page follows (docs/design/android-bridge-contract.md).

/** True where the host rings for a call, so the page does not. */
export const hostRings = (win) => !!win?.__efandroid?.call;

// a contact nobody named carries its identifier, whole or cut
const IDENTIFIER = /^[0-9a-f]{6,}(\u2026|\.\.\.)?([0-9a-f]{4,})?$/i;

/** The name to show for the other side: never an identifier. */
export function callName(alias, fallback) {
  const shown = String(alias ?? '').trim();
  return shown && !IDENTIFIER.test(shown) ? shown : fallback;
}

/**
 * Follows the host: a ring the user accepted outside the page (taken at the start too: the page may have been
 * loaded after the yes), and a call hung up there. Answers with how to stop.
 */
export function followHost({ host, on, accept, end }) {
  const take = async () => {
    try {
      const ring = await host.accepted();
      if (ring?.callId) await accept(ring);
    } catch (err) {
      console.warn('the accepted call cannot be taken', err);
    }
  };
  const offs = [on('call:accept', take), on('call:hangup', () => end())];
  take();
  return () => offs.forEach((off) => off?.());
}
