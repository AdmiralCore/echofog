// The contact link is the long one while the short one is not to be had: an open window asks again.
export const SHORT_RETRY_MS = 10000;

/** After how long to ask for the link again; 0 when the view needs no more asking. */
export const shortRetry = (view) => (view && view.shortPending ? SHORT_RETRY_MS : 0);

/**
 * One asking for the contact link: show takes what came, a shown link that still waits for its short form stays through an
 * error (fail gets every other one), and again is called with the delay while there is more to ask for.
 */
export async function askLink({ shown, get, show, again, fail }) {
  let view = shown;
  try {
    view = await get();
    show(view);
  } catch (err) {
    if (!shortRetry(view)) return fail(err);
  }
  if (shortRetry(view)) again(shortRetry(view));
}
