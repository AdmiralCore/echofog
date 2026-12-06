package org.echofog.android;

import java.util.Arrays;
import java.util.function.LongSupplier;

/**
 * The microphone of a voice message (985). It is the host's own path, apart from the calls' CallGate: it
 * opens only on a press of the user on the window, shows an indicator the page cannot draw or hide, gives
 * the page the microphone once and for that press, and ends when the app leaves the front. Pure Java.
 */
final class VoiceGate {
    /** How long after a finger left the window it still counts as the press of a request. */
    static final long GESTURE_MS = 2_000;
    /** How long an armed press waits for the page to take the microphone. */
    static final long GRANT_WAIT_MS = 10_000;
    /** The longest recording (five minutes) and the time the page needs to start it and to hand it over. */
    static final long MAX_MS = 330_000;
    /** How long the page has to end its recording after the app left the front. */
    static final long STOP_WAIT_MS = 1_500;

    /** What the page is told when the app leaves the front. */
    static final String PAGE_STOP = "{\"event\":\"voice:stop\"}";

    private static final String AUDIO_CAPTURE = "android.webkit.resource.AUDIO_CAPTURE";
    private static final String OK = "{\"ok\":true}";

    interface Phone {
        boolean micAllowed();

        /** Asks the user for the microphone; micAnswered() follows. */
        void askMic();

        /** The indicator of a recording, drawn by the host over the page. */
        void indicator(boolean on);

        /** An event of the host for the page. */
        void tellPage(String event);

        /** Loads the page anew: what it captures stops. */
        void dropPage();
    }

    private final Phone phone;
    private final CoreState.Timer timer;
    private final LongSupplier now;
    private boolean down;
    private long lastUp = Long.MIN_VALUE / 2;
    private boolean armed;
    private boolean granted;
    private Bridge.Reply asking; // the press that waits for the user's answer about the microphone
    private Runnable grantWait;
    private Runnable cap;
    private Runnable stopWait;

    VoiceGate(Phone phone, CoreState.Timer timer, LongSupplier now) {
        this.phone = phone;
        this.timer = timer;
        this.now = now;
    }

    /** A finger is on the window (true) or has left it (false). */
    synchronized void touch(boolean fingerDown) {
        down = fingerDown;
        if (!fingerDown) {
            lastUp = now.getAsLong();
        }
    }

    /** The page asks to record; only a press of the user lets it. */
    void arm(Bridge.Reply reply) {
        boolean ask = false;
        synchronized (this) {
            if (armed || asking != null) {
                reply.ok(error("busy"));
                return;
            }
            if (!down && now.getAsLong() - lastUp > GESTURE_MS) {
                reply.ok(error("gesture"));
                return;
            }
            if (phone.micAllowed()) {
                begin();
                reply.ok(OK);
                return;
            }
            asking = reply;
            ask = true;
        }
        if (ask) {
            phone.askMic();
        }
    }

    /** The user answered the question about the microphone. */
    void micAnswered() {
        Bridge.Reply reply;
        boolean yes;
        synchronized (this) {
            reply = asking;
            asking = null;
            if (reply == null) {
                return;
            }
            yes = phone.micAllowed();
            if (yes) {
                begin();
            }
        }
        reply.ok(yes ? OK : error("denied"));
    }

    /**
     * The web view asks for a device. True: the question was a voice message's and is answered here; false:
     * it is the calls' to answer.
     */
    synchronized boolean microphone(String origin, String[] resources, CallGate.Grant grant) {
        if (!armed || granted
                || !(Assets.ORIGIN.equals(origin) || (Assets.ORIGIN + "/").equals(origin))
                || resources.length != 1 || !AUDIO_CAPTURE.equals(resources[0])) {
            return false;
        }
        granted = true;
        cancel(grantWait);
        grantWait = null;
        grant.grant(Arrays.copyOf(resources, 1));
        return true;
    }

    /** The page has ended its recording (or gave it up). */
    void done(Bridge.Reply reply) {
        synchronized (this) {
            end();
        }
        reply.ok(OK);
    }

    /** The app is no longer in front: the recording stops, by the page if it can, else with the page. */
    synchronized void background() {
        if (asking != null) {
            asking = null;
        }
        if (!armed) {
            return;
        }
        cancel(grantWait);
        grantWait = null;
        cancel(cap);
        cap = null;
        phone.tellPage(PAGE_STOP);
        stopWait = timer.after(STOP_WAIT_MS, () -> {
            synchronized (VoiceGate.this) {
                if (!armed) {
                    return;
                }
                end();
            }
            phone.dropPage();
        });
    }

    /** The page that asked is gone. */
    synchronized void pageGone() {
        asking = null;
        end();
    }

    private void begin() {
        armed = true;
        granted = false;
        phone.indicator(true);
        grantWait = timer.after(GRANT_WAIT_MS, () -> {
            synchronized (VoiceGate.this) {
                if (armed && !granted) {
                    end();
                }
            }
        });
        cap = timer.after(MAX_MS, () -> {
            synchronized (VoiceGate.this) {
                end();
            }
        });
    }

    private void end() {
        cancel(grantWait);
        cancel(cap);
        cancel(stopWait);
        grantWait = null;
        cap = null;
        stopWait = null;
        granted = false;
        if (armed) {
            armed = false;
            phone.indicator(false);
        }
    }

    private static void cancel(Runnable canceller) {
        if (canceller != null) {
            canceller.run();
        }
    }

    private static String error(String word) {
        return "{\"error\":\"" + word + "\"}";
    }
}
