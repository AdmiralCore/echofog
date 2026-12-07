package org.echofog.android;

/**
 * How the phone asks who holds it before it hands the account to a new device (GUEST-BOOTSTRAP). The package of a link
 * carries the root of the account, so an unlocked app is not enough.
 */
final class LinkOwner {
    enum Way {
        /** The system's prompt: a fingerprint or the screen lock (Android 11 and later). */
        PROMPT,
        /** The system's screen for the lock (before Android 11). */
        KEYGUARD,
        /** There is no screen lock to ask: the person is told so and decides. */
        NO_LOCK
    }

    private LinkOwner() {}

    static Way way(boolean deviceSecure, int sdk) {
        if (!deviceSecure) {
            return Way.NO_LOCK;
        }
        return sdk >= 30 ? Way.PROMPT : Way.KEYGUARD;
    }
}
