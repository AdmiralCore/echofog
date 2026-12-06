package org.echofog.android;

/**
 * The steps of the first-run screen "Sign in from another device" (MULTIDEVICE-2B-5), told from what the core answered: no
 * Android here, so the JVM tests reach it. The core is asked every {@link #POLL_MS} milliseconds.
 */
final class LinkSteps {
    static final long POLL_MS = 1500;

    enum Step {
        /** The guest starts and has no server yet: no invitation to show. */
        STARTING,
        /** The invitation is shown; the main device has not answered. */
        INVITATION,
        /** The main device answered: the six digits are shown to compare. */
        CODE,
        /** The person said they match: the confirmation on the main device is awaited. */
        CONFIRMED,
        /** The profile is made from the package. */
        DONE
    }

    private LinkSteps() {}

    /** The step for what the core answered: "" is no answer yet. */
    static Step of(String invitation, String code, boolean matched, String received) {
        if (received != null && !received.isEmpty()) {
            return Step.DONE;
        }
        if (invitation == null || invitation.isEmpty()) {
            return Step.STARTING;
        }
        if (code == null || code.isEmpty()) {
            return Step.INVITATION;
        }
        return matched ? Step.CONFIRMED : Step.CODE;
    }

    /** The six digits as they are read aloud: "482 913". */
    static String digits(String code) {
        String d = code == null ? "" : code.replaceAll("\\D", "");
        return d.length() == 6 ? d.substring(0, 3) + " " + d.substring(3) : d;
    }

    /** Whether the profile of a finished link came without the copy of the account (contacts and spaces come later). */
    static boolean withoutCopy(String received) {
        return "nocopy".equals(received);
    }
}
