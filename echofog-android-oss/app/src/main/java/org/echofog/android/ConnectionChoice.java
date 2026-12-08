package org.echofog.android;

/**
 * Whether the user agreed to stay connected: a foreground service with its permanent notification,
 * and more battery. It is opt-in: without a yes only the scheduled job fetches. The answer comes from
 * the host's own dialog or its notification button, never from the page.
 */
final class ConnectionChoice {
    static final String KEY = "stay_connected";
    private static final String YES = "yes";
    private static final String NO = "no";

    interface Read {
        String get(String key); // null when nothing was written
    }

    interface Write {
        void put(String key, String value);
    }

    private final Read read;
    private final Write write;

    ConnectionChoice(Read read, Write write) {
        this.read = read;
        this.write = write;
    }

    /** The question has not been answered yet. */
    boolean unanswered() {
        String v = read.get(KEY);
        return !YES.equals(v) && !NO.equals(v);
    }

    boolean granted() {
        return YES.equals(read.get(KEY));
    }

    void answer(boolean yes) {
        write.put(KEY, yes ? YES : NO);
    }

    static final String BATTERY_KEY = "battery_asked";

    /**
     * The system's request to leave the battery saver is due after a yes, once: not when the app is
     * exempt already, not again after the user has seen it (a refusal there is the user's answer).
     */
    boolean batteryDue(boolean exemptAlready) {
        return granted() && !exemptAlready && !YES.equals(read.get(BATTERY_KEY));
    }

    void batteryAsked() {
        write.put(BATTERY_KEY, YES);
    }
}
