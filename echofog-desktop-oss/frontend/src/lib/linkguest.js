// The pure part of the first-run screen "Sign in from another device" (MULTIDEVICE-2B-4).

import { COUNTRY_CODES } from './country.js';

/** How often the screen asks the core how the link is going. */
export const POLL_MS = 1500;

/** The shortest password of a new profile (the same as for a new identity). */
export const MIN_LINK_PASSWORD = 8;

/** Whether the two password fields may start the link. */
export const linkPasswordOk = (password, confirm) =>
  typeof password === 'string' && password.length >= MIN_LINK_PASSWORD && password === confirm;

/** Whether the country field may start the link. */
export const linkCountryOk = (code) => COUNTRY_CODES.includes(code);

/** What went wrong, told apart for the words on the screen: the invitation is too old, or anything else. */
export function linkProblem(err) {
  const text = String((err && err.message) || err || '');
  return /expired|истек|истёк|срок/i.test(text) ? 'expired' : 'failed';
}

/** The six digits as they are read aloud: "482 913". */
export function codeText(code) {
  const digits = String(code || '').replace(/\D/g, '');
  return digits.length === 6 ? digits.slice(0, 3) + ' ' + digits.slice(3) : digits;
}

/** The step of the screen from what the core answered: the QR, the digits, or done. */
export function linkStep(state) {
  if (!state) return 'wait';
  if (state.done) return 'done';
  return state.code ? 'code' : 'wait';
}
