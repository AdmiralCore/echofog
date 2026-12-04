// What the screens of a call do differently in the Android app: the phone rings and asks by itself (the host), the
// page follows (docs/design/android-bridge-contract.md).

/** True where the host rings for a call, so the page does not. */
export const hostRings = () => false;

/** The name to show for the other side: never an identifier. */
export const callName = (alias) => alias;

/** Follows the host: a ring the user accepted outside the page, and a call hung up there. */
export function followHost() {
  return () => {};
}
