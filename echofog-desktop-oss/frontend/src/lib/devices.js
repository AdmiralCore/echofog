// The pure part of "Settings → Devices" (MULTIDEVICE-2B3): the list as it is shown and the text of an invitation.

/** What the invitation of a new device looks like when pasted (the text of its QR). */
export const LINK_SCHEME = 'echofog://link/1';

/** Whether the pasted text may be an invitation; the core decides for real. */
export const looksLikeInvitation = (text) => typeof text === 'string' && text.trim().startsWith(LINK_SCHEME);

/** The six digits as they are read aloud: "482 913". */
export function codeText(code) {
  const digits = String(code || '').replace(/\D/g, '');
  return digits.length === 6 ? digits.slice(0, 3) + ' ' + digits.slice(3) : digits;
}

/** The list for the screen: this device first, then the one that writes, then the others by when they came. */
export function deviceRows(list) {
  return (Array.isArray(list) ? list : [])
    .map((d) => ({ id: d.id || '', label: d.label || '', primary: !!d.primary, this: !!d.this, added: Number(d.added) || 0 }))
    .sort((a, b) => (b.this - a.this) || (b.primary - a.primary) || (a.added - b.added));
}
