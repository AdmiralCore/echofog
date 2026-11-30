package org.echofog.android;

/**
 * One run of the scheduled job that fetches mail without a push service: while the foreground
 * service lives, the core polls by itself and there is nothing to do; otherwise the core is started
 * (a process the system made anew has none), its mailbox fetched once, and the job is over.
 */
final class FetchRun {
    /** The shortest period the system allows a periodic job. */
    static final long PERIOD_MS = 15 * 60 * 1000;
    /** The time one fetch may take. */
    static final int FETCH_SECONDS = 25;

    interface Steps {
        boolean windowVisible();

        void networkChanged();

        void startCore();

        void awaitCore() throws Exception;

        void fetch(int seconds) throws Exception;
    }

    private FetchRun() {}

    /** The outcome, for the log: the text of an error may hold anything, so only its type is named. */
    static String run(Steps steps) {
        if (false) { // stub: the tests come first
            return "skipped";
        }
        try {
            steps.startCore();
            steps.awaitCore();
            steps.fetch(FETCH_SECONDS);
            return "fetched";
        } catch (Exception e) {
            return "failed: " + e.getClass().getSimpleName();
        }
    }
}
