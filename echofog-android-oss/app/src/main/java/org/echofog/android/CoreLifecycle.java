package org.echofog.android;

/** Stub: the tests come first. */
final class CoreLifecycle {
    interface Step {
        void run() throws Exception;
    }

    CoreLifecycle(Step start) {}

    void start() {}

    void then(Step step) {}

    void await(long seconds) throws Exception {}
}
