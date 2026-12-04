package org.echofog.android;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;

/**
 * The host's side of a call (docs/design/android-client.md): the microphone, the foreground service,
 * the audio route and the core's call state are held from the moment the page asks for the call, and
 * no longer than the call. Pure Java: the Android parts are behind Phone.
 */
final class CallGate {
    /** How long the host holds a microphone for a join that does not come. */
    static final long JOIN_WAIT_MS = 30_000;
    /** How long the media link between the page and the core may stay down. */
    static final long LINK_WAIT_MS = 60_000;
    /** How often the core is asked whether it still holds the call. */
    static final long ROOM_MS = 5_000;

    private static final String AUDIO_CAPTURE = "android.webkit.resource.AUDIO_CAPTURE";
    private static final String LINK = "\"event\":\"call:media_link\"";

    /** Why there is no call. */
    enum Refusal {
        NO_MIC,
        HIDDEN,
        SERVICE,
        DECLINED
    }

    /** How long the user's yes waits for the call it was said about. */
    static final long CONSENT_MS = 60_000;
    /** How long the page has to leave a call the user hung up outside it. */
    static final long HANGUP_MS = 3_000;
    /** The action of the "end" button of the call's notification. */
    static final String HANGUP = "org.echofog.android.HANGUP";
    /** What the page is told when the user hung up outside it. */
    static final String PAGE_HANGUP = "{\"event\":\"call:hangup\"}";

    interface Waiter {
        void ok();

        void no(Refusal why);
    }

    /** The web view's question about the microphone. */
    interface Grant {
        void grant(String[] resources);

        void deny();
    }

    /** What the gate does on the phone. None of these may call back before it returns. */
    interface Phone {
        boolean windowVisible();

        boolean micAllowed();

        /** Asks the user; micAnswered() follows. */
        void askMic();

        /**
         * Asks the user in the host's own dialog whether a call may start; userAnswered(ticket) follows.
         * invite holds the arguments of InviteToCall when the page calls somebody, else null.
         */
        void askUser(int ticket, String invite);

        /** An event of the host for the page. */
        void tellPage(String event);

        /** Starts the call's service; serviceStarted() or serviceFailed() follows. Throws if refused. */
        void startService();

        void stopService();

        /** The audio of the phone goes into or out of the mode of a call. */
        void audio(boolean call);

        void keepCore(boolean call);

        /** Ends the call in the core. */
        void leaveCore();

        /** Loads the page anew: what it captures stops. */
        void dropPage();

        /** Asks the core whether it holds a call; roomGone() follows if not. */
        void checkRoom();
    }

    private enum State {
        IDLE,
        ASKING,
        STARTING,
        READY, // the service runs, the core has not joined yet
        ACTIVE
    }

    private final Phone phone;
    private final CoreState.Timer timer;
    private final List<Waiter> waiting = new ArrayList<>();
    private State state = State.IDLE;
    private boolean refused; // the page's microphone was refused: its join is refused without asking again
    private Runnable joinWait;
    private Runnable linkWait;
    private Runnable roomLook;
    private int turn; // a delayed step of an earlier call does nothing

    CallGate(Phone phone, CoreState.Timer timer) {
        this.phone = phone;
        this.timer = timer;
    }

    /** The web view asks for a device for origin. Only the app's own page gets one: the microphone. */
    synchronized void microphone(String origin, String[] resources, Grant grant) {
        if (!(Assets.ORIGIN.equals(origin) || (Assets.ORIGIN + "/").equals(origin))
                || !Arrays.asList(resources).contains(AUDIO_CAPTURE)) {
            grant.deny();
            return;
        }
        if (state == State.IDLE) {
            refused = false;
        }
        want(new Waiter() {
            @Override
            public void ok() {
                grant.grant(new String[] {AUDIO_CAPTURE});
            }

            @Override
            public void no(Refusal why) {
                refused = why == Refusal.NO_MIC;
                grant.deny();
            }
        });
    }

    /** The user said yes outside the page: to one call, or (null) to the next one. */
    synchronized void consent(String callId) {}

    synchronized void userAnswered(int ticket, boolean yes) {}

    /** The page calls somebody; ok lets the invitation reach the core, and invited() must follow it. */
    synchronized void invite(String args, Waiter waiter) {
        waiter.ok();
    }

    /** The call the invitation opened, or null when the core refused it. */
    synchronized void invited(String callId) {}

    /** The user ends the call outside the page. */
    synchronized void hangUp() {}

    /** An action of the call's notification; false when it is none of the gate's. */
    boolean action(String action) {
        return false;
    }

    /** The page joins a call; ok lets the join reach the core, and joined() must follow it. */
    synchronized void join(String callId, Waiter waiter) {
        if (refused) {
            refused = false;
            waiter.no(Refusal.NO_MIC);
            return;
        }
        want(new Waiter() {
            @Override
            public void ok() {
                joinWait = cancel(joinWait); // the core's answer comes now
                waiter.ok();
            }

            @Override
            public void no(Refusal why) {
                waiter.no(why);
            }
        });
    }

    private void want(Waiter waiter) {
        switch (state) {
            case IDLE:
                if (!phone.windowVisible()) {
                    waiter.no(Refusal.HIDDEN); // a microphone service starts from a window in front only
                    return;
                }
                waiting.add(waiter);
                if (phone.micAllowed()) {
                    begin();
                } else {
                    state = State.ASKING;
                    phone.askMic();
                }
                break;
            case ASKING:
            case STARTING:
                waiting.add(waiter);
                break;
            default:
                waiter.ok();
                break;
        }
    }

    synchronized void micAnswered() {
        if (state != State.ASKING) {
            return;
        }
        if (!phone.micAllowed()) {
            state = State.IDLE;
            answer(Refusal.NO_MIC);
            return;
        }
        begin();
    }

    private void begin() {
        state = State.STARTING;
        phone.keepCore(true);
        try {
            phone.startService();
        } catch (RuntimeException e) {
            serviceFailed();
        }
    }

    /** The service shows its notification. False tells it that no call wants it: it stops itself. */
    synchronized boolean serviceStarted() {
        if (state == State.STARTING) {
            state = State.READY;
            phone.audio(true);
            joinWait = after(JOIN_WAIT_MS, () -> end(true, true));
            answer(null);
        }
        return state != State.IDLE;
    }

    synchronized void serviceFailed() {
        if (state == State.STARTING) {
            state = State.IDLE;
            phone.keepCore(false);
            answer(Refusal.SERVICE);
        }
    }

    /** The service is gone without the gate asking for it. */
    synchronized void serviceGone() {
        if (state == State.READY || state == State.ACTIVE) {
            end(true, true);
        }
    }

    synchronized void joined(boolean ok) {
        if (!ok) {
            if (state == State.READY) {
                end(false, false);
            }
            return;
        }
        if (state == State.IDLE) {
            phone.leaveCore(); // the call ended while the core was joining
        } else if (state == State.READY) {
            state = State.ACTIVE;
            joinWait = cancel(joinWait);
            watchRoom();
        }
    }

    /** The page leaves its call. */
    synchronized void left() {
        refused = false;
        end(false, false);
    }

    /** The page's document is gone, and its media with it. */
    synchronized void pageGone() {
        refused = false;
        if (state != State.IDLE) {
            end(true, false);
        }
    }

    /** An event of the core, as the binding writes it: only that of the media link matters here. */
    synchronized void event(String json) {
        if (state != State.ACTIVE || !json.contains(LINK)) {
            return;
        }
        if (json.contains("\"up\":true")) {
            linkWait = cancel(linkWait);
        } else if (linkWait == null) {
            linkWait = after(LINK_WAIT_MS, () -> end(true, true));
        }
    }

    /** The core holds no call: it ended there (the others closed it). */
    synchronized void roomGone() {
        if (state == State.ACTIVE) {
            end(false, true);
        }
    }

    synchronized boolean inCall() {
        return state != State.IDLE;
    }

    private void watchRoom() {
        roomLook = after(ROOM_MS, () -> {
            phone.checkRoom();
            watchRoom();
        });
    }

    private void end(boolean leave, boolean drop) {
        State was = state;
        state = State.IDLE;
        turn++;
        joinWait = cancel(joinWait);
        linkWait = cancel(linkWait);
        roomLook = cancel(roomLook);
        if (was == State.READY || was == State.ACTIVE) {
            phone.audio(false);
            // a service not started yet is not stopped here: Android ends an app that stops one before
            // its notification showed. serviceStarted() tells it to stop itself.
            phone.stopService();
        }
        if (was != State.IDLE && was != State.ASKING) {
            phone.keepCore(false);
        }
        answer(Refusal.SERVICE);
        if (leave) {
            phone.leaveCore();
        }
        if (drop) {
            phone.dropPage();
        }
    }

    /** Answers everyone who waits: yes for null. */
    private void answer(Refusal why) {
        List<Waiter> now = new ArrayList<>(waiting);
        waiting.clear();
        for (Waiter w : now) {
            if (why == null) {
                w.ok();
            } else {
                w.no(why);
            }
        }
    }

    private Runnable after(long ms, Runnable task) {
        int mine = turn;
        return timer.after(ms, () -> {
            synchronized (this) {
                if (mine == turn) {
                    task.run();
                }
            }
        });
    }

    private static Runnable cancel(Runnable pending) {
        if (pending != null) {
            pending.run();
        }
        return null;
    }
}
