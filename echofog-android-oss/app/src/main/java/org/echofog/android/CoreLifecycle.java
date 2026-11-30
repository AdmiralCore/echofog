package org.echofog.android;

/** Stub: the tests come first. */
final class CoreLifecycle {
    interface Node {
        void start() throws Exception;

        void stop() throws Exception;
    }

    CoreLifecycle(Node node) {}

    void start() {}

    void stop() {}

    void await(long seconds) throws Exception {}
}
