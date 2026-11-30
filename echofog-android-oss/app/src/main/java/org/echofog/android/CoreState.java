package org.echofog.android;

/** Stub: the tests come first. */
final class CoreState {
    static final long GRACE_MS = 0;

    interface Core {
        void apply(String state);
    }

    interface Timer {
        Runnable after(long ms, Runnable task);
    }

    CoreState(Core core, Timer timer) {}

    void window(boolean visible) {}

    void service(boolean alive) {}

    void coreStarted() {}

    boolean windowVisible() {
        return false;
    }

    boolean serviceAlive() {
        return false;
    }
}
