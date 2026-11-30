package org.echofog.android;

/** Stub: the tests come first. */
final class FetchRun {
    static final int FETCH_SECONDS = 0;
    static final long PERIOD_MS = 0;

    interface Steps {
        boolean serviceAlive();

        void startCore();

        void awaitCore() throws Exception;

        void fetch(int seconds) throws Exception;
    }

    static String run(Steps steps) {
        return "";
    }
}
