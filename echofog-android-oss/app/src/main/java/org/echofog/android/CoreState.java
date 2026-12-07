package org.echofog.android;

/**
 * Which lifecycle state the core is told (docs/design/android-client.md §3): the window in front is
 * "foreground"; a hidden window with the foreground service is "standby"; neither is "suspended". While a
 * call runs the core stays in the foreground, whatever the window does: a step down closes sessions.
 *
 * <p>Foreground is told at once. A step down waits a grace time: a user who switches away for a
 * moment must not lose the sessions, which "standby" (all but the mailbox relays) and "suspended" close.
 */
final class CoreState {
    static final String FOREGROUND = "foreground";
    static final String STANDBY = "standby";
    static final String SUSPENDED = "suspended";
    static final long GRACE_MS = 30_000;

    interface Core {
        void apply(String state);
    }

    interface Timer {
        /** Runs task after ms; the result cancels it. */
        Runnable after(long ms, Runnable task);
    }

    private final Core core;
    private final Timer timer;
    private boolean visible;
    private boolean service;
    private boolean call;
    private String told = FOREGROUND; // a core starts in the foreground state
    private Runnable cancel;
    private int turn; // a delayed step of an earlier turn that still runs does nothing

    CoreState(Core core, Timer timer) {
        this.core = core;
        this.timer = timer;
    }

    synchronized void window(boolean shown) {
        visible = shown;
        change();
    }

    synchronized void service(boolean alive) {
        service = alive;
        change();
    }

    /** A call runs, or not. */
    synchronized void call(boolean running) {
        call = running;
        change();
    }

    /** The state that holds now: a core is started in it. */
    synchronized String current() {
        return target();
    }

    /** A core has started in startedAs; what changed while it started is told at once. */
    synchronized void coreStarted(String startedAs) {
        drop();
        told = startedAs;
        tell(target());
    }

    synchronized boolean windowVisible() {
        return visible;
    }

    synchronized boolean serviceAlive() {
        return service;
    }

    private String target() {
        if (visible || call) {
            return FOREGROUND;
        }
        return service ? STANDBY : SUSPENDED;
    }

    private void change() {
        drop();
        String next = target();
        if (next.equals(told)) {
            return;
        }
        if (next.equals(FOREGROUND)) {
            tell(next);
            return;
        }
        int mine = turn;
        cancel = timer.after(GRACE_MS, () -> {
            synchronized (this) {
                if (mine == turn) {
                    cancel = null;
                    tell(target());
                }
            }
        });
    }

    private void drop() {
        turn++;
        if (cancel != null) {
            cancel.run();
            cancel = null;
        }
    }

    private void tell(String state) {
        if (!state.equals(told)) {
            told = state;
            core.apply(state);
        }
    }
}
