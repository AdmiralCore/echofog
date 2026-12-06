package org.echofog.android;

import java.util.function.LongSupplier;

/**
 * The microphone of a voice message (985). It is the host's own path, apart from the calls' CallGate: it
 * opens only on a press of the user on the window, shows an indicator the page cannot draw or hide, gives
 * the page the microphone once and for that press, and ends when the app leaves the front. Pure Java.
 */
final class VoiceGate {
    static final long GESTURE_MS = 2_000;

    interface Phone {
        boolean micAllowed();

        void askMic();

        void indicator(boolean on);

        void tellPage(String event);

        void dropPage();
    }

    VoiceGate(Phone phone, CoreState.Timer timer, LongSupplier now) {
    }

    void touch(boolean down) {
    }

    void arm(Bridge.Reply reply) {
    }

    void micAnswered() {
    }

    boolean microphone(String origin, String[] resources, CallGate.Grant grant) {
        return false;
    }

    void done(Bridge.Reply reply) {
    }

    void background() {
    }

    void pageGone() {
    }
}
