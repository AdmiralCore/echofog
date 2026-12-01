package org.echofog.android;

/**
 * One run of the scheduled job that fetches mail without a push service. While the window is shown
 * the core polls by itself. Otherwise the job does, beside the foreground service too: that service
 * does not keep the processor awake, so the core's own pauses can last far longer than they say.
 */
final class FetchRun {
    /** The shortest period the system allows a periodic job. */
    static final long PERIOD_MS = 15 * 60 * 1000;
    /** The time one fetch may take. */
    static final int FETCH_SECONDS = 25;

    interface Steps {
        /** Whether the account was made: without one there is nothing to start. */
        boolean accountExists();

        boolean windowVisible();

        /** Tells the core to look at the network again: without the service nobody watched it. */
        void networkChanged();

        void startCore();

        void awaitCore() throws Exception;

        void fetch(int seconds) throws Exception;
    }

    private FetchRun() {}

    /** The outcome, for the log: the text of an error may hold anything, so only its type is named. */
    static String run(Steps steps) {
        if (!steps.accountExists()) {
            return "no account";
        }
        if (steps.windowVisible()) {
            return "skipped";
        }
        try {
            steps.startCore();
            steps.awaitCore();
            steps.networkChanged();
            steps.fetch(FETCH_SECONDS);
            return "fetched";
        } catch (Exception e) {
            return "failed: " + e.getClass().getSimpleName();
        }
    }
}
