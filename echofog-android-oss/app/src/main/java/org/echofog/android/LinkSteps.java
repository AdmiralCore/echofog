package org.echofog.android;

/**
 * The steps of the first-run screen "Sign in from another device" (MULTIDEVICE-2B-5), told from what the core answered: no
 * Android here, so the JVM tests reach it. The core is asked every {@link #POLL_MS} milliseconds.
 */
final class LinkSteps {
    static final long POLL_MS = 1500;
    /** How long the guest may look for a server before the screen says so. */
    static final long START_LIMIT_MS = 30_000;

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

    /** Whether a guest that began at startedMs and has no invitation at nowMs has looked long enough. */
    static boolean startTimedOut(String invitation, long startedMs, long nowMs) {
        return (invitation == null || invitation.isEmpty()) && nowMs - startedMs >= START_LIMIT_MS;
    }

    /** The two-letter country the person typed, in lower case; "" when the text is none. */
    static String countryCode(String text) {
        String code = text == null ? "" : text.trim().toLowerCase(java.util.Locale.ROOT);
        return code.matches("[a-z]{2}") ? code : "";
    }

    /** The country by the telephony: where the network is, else the SIM; "" when neither says. */
    static String telephonyCountry(String network, String sim) {
        String code = countryCode(network);
        return code.isEmpty() ? countryCode(sim) : code;
    }

    /** The entry lines the person pasted: one per line, blank lines and the spaces around dropped. */
    static java.util.List<String> entryLines(String text) {
        java.util.List<String> lines = new java.util.ArrayList<>();
        for (String line : (text == null ? "" : text).split("\\R")) {
            if (!line.trim().isEmpty()) {
                lines.add(line.trim());
            }
        }
        return lines;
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
