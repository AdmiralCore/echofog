// The voluntary mail server (protocol 2): what the settings card shows of GetVolunteer.

const STEPS = ['public-ip', 'port', 'outside', 'always-on'];

/** checkLines(st): the steps of a self-check just run, each with the words for how it went. */
export function checkLines(st) {
  if (!st?.checked) return [];
  return STEPS.map((id) => {
    const ok = !(st.failed || []).includes(id);
    // too early to ask our server again: nothing is known of the port or of the way from outside
    const wait = !ok && st.retryMinutes > 0 && (id === 'port' || id === 'outside');
    return { id, ok, key: `volunteer.step.${id}.${ok ? 'ok' : wait ? 'wait' : 'no'}` };
  });
}

export const canTurnOn = (st) => !!st && st.protocol === 2 && !st.enabled && !!st.offer;

/** The switch is there only after a passed self-check, or while the role is on. */
export const showToggle = (st) => canTurnOn(st) || (!!st && st.protocol === 2 && !!st.enabled);
