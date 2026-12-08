// The contact link is the long one while the short one is not to be had: an open window asks again.
export const SHORT_RETRY_MS = 10000;

/** After how long to ask for the link again; 0 when the view needs no more asking. */
export const shortRetry = (view) => (view && view.shortPending ? SHORT_RETRY_MS : 0);
