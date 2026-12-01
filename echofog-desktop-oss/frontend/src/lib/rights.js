// Rights the window reads from the core's answers (UI-POLISH-2): stub for the red tests.

/** Whether an error from the core says the person may not do it. */
export function isNoRightError() {
  return false;
}

/** Whether a group's members list says this person may list its banned accounts. */
export function mayListBans() {
  return false;
}
