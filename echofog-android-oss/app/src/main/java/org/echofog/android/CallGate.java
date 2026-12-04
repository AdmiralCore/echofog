package org.echofog.android;

/** The host's side of a call (stub). */
final class CallGate {
    static final long JOIN_WAIT_MS = 30_000;
    static final long LINK_WAIT_MS = 60_000;
    static final long ROOM_MS = 5_000;

    enum Refusal {
        NO_MIC,
        HIDDEN,
        SERVICE
    }

    interface Waiter {
        void ok();

        void no(Refusal why);
    }

    interface Grant {
        void grant(String[] resources);

        void deny();
    }

    interface Phone {
        boolean windowVisible();

        boolean micAllowed();

        void askMic();

        void startService();

        void stopService();

        void audio(boolean call);

        void keepCore(boolean call);

        void leaveCore();

        void dropPage();

        void checkRoom();
    }

    CallGate(Phone phone, CoreState.Timer timer) {}

    void microphone(String origin, String[] resources, Grant grant) {}

    void join(Waiter waiter) {}

    void joined(boolean ok) {}

    void left() {}

    void micAnswered() {}

    boolean serviceStarted() {
        return false;
    }

    void serviceFailed() {}

    void serviceGone() {}

    void event(String json) {}

    void roomGone() {}

    void pageGone() {}

    boolean inCall() {
        return false;
    }
}
