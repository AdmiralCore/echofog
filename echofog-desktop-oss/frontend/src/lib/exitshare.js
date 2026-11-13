// The link of this computer's exit as the sharing card hands it out (EXIT-SHARE-1).

export const EXIT_FORM_WEB = 'web';
export const EXIT_FORM_APP = 'app';

/** The name the QR code of the link is saved under. */
export const QR_FILE = 'echofog-exit.png';

/**
 * The value of the link in the chosen form, exactly as GetExitLink answered it: the https page for
 * messengers by default, the echofog:// link when asked for, and the app link when the core has no
 * https form. Empty when there is no link. It is never trimmed, wrapped or rebuilt: the copy button
 * must put on the clipboard exactly what `v2 link check` accepts.
 */
export function exitLinkValue(info, form = EXIT_FORM_WEB) {
  if (!info) return '';
  if (form === EXIT_FORM_APP) return info.link || '';
  return info.web || info.link || '';
}

/**
 * The value the share action puts into a chat. A custom echofog:// scheme is not clickable in a
 * messenger, so the https form goes out even when the card shows the app form; the app link stays
 * as a fallback for a core that has no page host.
 */
export function shareLinkValue(info, form = EXIT_FORM_WEB) {
  return exitLinkValue(info, form);
}

/** Whether the link is one line of printable characters (no wraps, spaces or control bytes). */
export function isOneLine(link) {
  return typeof link === 'string' && link.length > 0 && !/[\s\u0000-\u001f\u007f]/.test(link);
}

/** The message a contact gets: the whole link, then the warning about whose address traffic leaves with. */
export function shareMessage(link, warning) {
  return `${link}\n\n${warning}`;
}
