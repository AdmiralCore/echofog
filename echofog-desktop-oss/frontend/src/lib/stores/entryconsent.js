import { App, errText } from '../api.js';
import { tr } from '../i18n/index.js';
import { ask } from './dialog.js';

/**
 * With a relay-only route the entry node named by someone's link is dialed only when the user agrees:
 * the core answers entry-needs-consent, and remembers the answer "connect" for that node.
 */
export async function withEntryConsent(link, run) {
  try {
    return await run();
  } catch (err) {
    if (!errText(err).includes('entry-needs-consent')) throw err;
    if (!(await ask({ message: tr('links.consent.text'), confirm: tr('links.consent.connect') }))) {
      throw new Error(tr('links.consent.cancelled'));
    }
    await App.AllowLinkEntry(link);
    return run();
  }
}
