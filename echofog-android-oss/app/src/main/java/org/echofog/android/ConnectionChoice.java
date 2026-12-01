package org.echofog.android;

/** Stub: the tests come first. */
final class ConnectionChoice {
    static final String KEY = "stay_connected";

    interface Read {
        String get(String key);
    }

    interface Write {
        void put(String key, String value);
    }

    ConnectionChoice(Read read, Write write) {}

    boolean unanswered() {
        return false;
    }

    boolean granted() {
        return true;
    }

    void answer(boolean yes) {}
}
