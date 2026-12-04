package org.echofog.android;

/** The incoming call of the phone, from the core's event to the user's answer. Pure Java. */
final class Ringer {
    /** How long an invitation nobody answers rings. */
    static final long RING_MS = 45_000;

    /** An invitation. name is null when the caller has none that can be shown. */
    static final class Ring {
        final String callId;
        final String coordinator;
        final String from;
        final String name;

        Ring(String callId, String coordinator, String from, String name) {
            this.callId = callId;
            this.coordinator = coordinator;
            this.from = from;
            this.name = name;
        }
    }

    /** What the phone does about a ring. */
    interface Bell {
        void show(Ring ring);

        void hide();

        /** The user accepted: the page may ask for the ring. */
        void tellPage();
    }

    private final Bell bell;
    private final CallGate gate;
    private final CoreState.Timer timer;

    Ringer(Bell bell, CallGate gate, CoreState.Timer timer) {
        this.bell = bell;
        this.gate = gate;
        this.timer = timer;
    }

    /** The name to show for a caller the contacts call alias; null when there is none to show. */
    static String name(String alias, String from) {
        return null;
    }

    synchronized void incoming(String callId, String coordinator, String from, String alias) {}

    /** The user's "accept". False when that call does not ring. */
    synchronized boolean accept(String callId) {
        return false;
    }

    synchronized void decline(String callId) {}

    /** The ringing invitation, or null. */
    synchronized Ring ringing() {
        return null;
    }

    /** The accepted ring, once. */
    synchronized Ring taken() {
        return null;
    }
}
