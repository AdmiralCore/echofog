// The "Me" screen's link: stub signatures for the red tests (ME-LINK-UI-1).

/** How often the "Me" screen asks again while the core has no link yet. */
export const LINK_RETRY_MS = 0;

/** The link to show and copy on the "Me" screen: '' when there is none yet. */
export function meLinkOf() {
  return '';
}

/** The i18n key of what to say when the core gives no link, or '' to show the core's own text. */
export function linkErrorKey() {
  return '';
}
