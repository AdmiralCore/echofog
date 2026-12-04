package org.echofog.android;

import java.util.regex.Pattern;

/** The incoming call of the phone, from the core's event to the user's answer. Pure Java. */
final class Ringer {
    /** How long an invitation nobody answers rings. */
    static final long RING_MS = 45_000;

    private static final Pattern IDENTIFIER = Pattern.compile("[0-9a-fA-F]{8,}(\\u2026|\\.\\.\\.)?");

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
    private Ring ringing;
    private Ring accepted; // waits for the page to ask
    private Runnable wait;

    Ringer(Bell bell, CallGate gate, CoreState.Timer timer) {
        this.bell = bell;
        this.gate = gate;
        this.timer = timer;
    }

    /** The name to show for a caller the contacts call alias; null when there is none to show. */
    static String name(String alias, String from) {
        if (alias == null) {
            return null;
        }
        String shown = alias.trim();
        // a contact nobody named carries its identifier, whole or cut
        return shown.isEmpty() || shown.equals(from) || IDENTIFIER.matcher(shown).matches() ? null : shown;
    }

    /** An invitation of a contact. A phone in a call, or ringing already, keeps to what it does. */
    synchronized void incoming(String callId, String coordinator, String from, String alias) {
        if (callId == null || callId.isEmpty() || ringing != null || gate.inCall()) {
            return; // the invitation stays in the chat
        }
        ringing = new Ring(callId, coordinator, from, name(alias, from));
        bell.show(ringing);
        wait = after(RING_MS, this::quiet);
    }

    /** The user's "accept". False when that call does not ring. */
    synchronized boolean accept(String callId) {
        if (ringing == null || !ringing.callId.equals(callId)) {
            return false;
        }
        Ring yes = ringing;
        quiet();
        accepted = yes;
        wait = after(CallGate.CONSENT_MS, () -> accepted = null);
        gate.consent(yes.callId);
        bell.tellPage();
        return true;
    }

    synchronized void decline(String callId) {
        if (ringing != null && ringing.callId.equals(callId)) {
            quiet();
        }
    }

    /** The ringing invitation, or null. */
    synchronized Ring ringing() {
        return ringing;
    }

    /** The accepted ring, once. */
    synchronized Ring taken() {
        Ring now = accepted;
        accepted = null;
        return now;
    }

    private void quiet() {
        cancel();
        if (ringing != null) {
            ringing = null;
            bell.hide();
        }
    }

    private Runnable after(long ms, Runnable task) {
        cancel();
        return timer.after(ms, () -> {
            synchronized (this) {
                task.run();
            }
        });
    }

    private void cancel() {
        if (wait != null) {
            wait.run();
            wait = null;
        }
    }
}
