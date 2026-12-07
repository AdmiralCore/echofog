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
    private static final String VIDEO_CAPTURE = "android.webkit.resource.VIDEO_CAPTURE";
    /** The page is told to put its camera out: the window went behind others, or the camera cannot be kept. */
    static final String CAMERA_OFF = "{\"event\":\"call:camera_off\"}";
    /** The user did not allow the camera: the page says so and offers the settings of the app. */
    static final String CAMERA_DENIED = "{\"event\":\"call:camera_denied\"}";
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

        boolean cameraAllowed();

        /** Asks the user for the camera (the system's question); cameraAnswered() follows. */
        void askCamera();

        /** The service of the call becomes a camera service too (on), or the microphone's alone again. Throws if refused. */
        void cameraService(boolean on);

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
        CONFIRMING, // the host's question whether a call may start
        ASKING,
        STARTING,
        READY, // the service runs, the core has not joined yet
        ACTIVE
    }

    private final Phone phone;
    private final CoreState.Timer timer;
    private final List<Waiter> waiting = new ArrayList<>();
    private State state = State.IDLE;
    private Refusal refused; // why the page's microphone was refused: its join is refused so, without asking again
    private Runnable joinWait;
    private Runnable linkWait;
    private Runnable roomLook;
    private int turn; // a delayed step of an earlier call does nothing
    // the user's yes that no call has used yet: to the call consentCall, or (null) to the next one
    private boolean consented;
    private String consentCall;
    private Runnable consentWait;
    private String boundCall; // the call the running attempt was allowed for; null: any
    private int ticket; // of the question on the screen
    private Waiter inviting; // the invitation that waits for the answer
    private boolean invitationOut; // allowed by the user, and not answered by the core yet
    private Runnable hangWait;
    private boolean cameraOn; // the page holds the camera, in this call
    private Grant cameraWait; // the web view's question about the camera, while the system's question is shown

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
            refused = null;
        }
        want(null, new Waiter() {
            @Override
            public void ok() {
                grant.grant(new String[] {AUDIO_CAPTURE});
            }

            @Override
            public void no(Refusal why) {
                refused = why == Refusal.NO_MIC || why == Refusal.DECLINED ? why : null;
                grant.deny();
            }
        });
    }

    /**
     * The web view asks for the camera. Only the app's own page gets it, alone (no other device with it), only
     * while a call runs, and only from a window in front: Android cuts a camera in the background anyway, and the
     * service of the call is a camera service from a visible window only.
     */
    synchronized void camera(String origin, String[] resources, Grant grant) {
        boolean own = Assets.ORIGIN.equals(origin) || (Assets.ORIGIN + "/").equals(origin);
        if (!own || resources == null || resources.length != 1 || !VIDEO_CAPTURE.equals(resources[0])
                || state != State.ACTIVE || cameraWait != null) {
            grant.deny();
            return;
        }
        if (!phone.windowVisible()) {
            phone.tellPage(CAMERA_OFF);
            grant.deny();
            return;
        }
        if (!phone.cameraAllowed()) {
            cameraWait = grant;
            phone.askCamera();
            return;
        }
        openCamera(grant);
    }

    private void openCamera(Grant grant) {
        try {
            phone.cameraService(true);
        } catch (RuntimeException e) {
            grant.deny(); // the system refused a camera service: the call stays a voice call
            return;
        }
        cameraOn = true;
        grant.grant(new String[] {VIDEO_CAPTURE});
    }

    /** The system's answer about the camera. */
    synchronized void cameraAnswered() {
        Grant waiting = cameraWait;
        cameraWait = null;
        if (waiting == null) {
            return;
        }
        if (state != State.ACTIVE || !phone.windowVisible()) {
            waiting.deny();
            return;
        }
        if (!phone.cameraAllowed()) {
            phone.tellPage(CAMERA_DENIED);
            waiting.deny();
            return;
        }
        openCamera(waiting);
    }

    /** The service could not become a camera service: the page lets the camera go, the call stays. */
    synchronized void cameraServiceFailed() {
        if (cameraOn) {
            cameraOn = false;
            phone.tellPage(CAMERA_OFF);
        }
    }

    /** The window went behind others: the camera goes out (Android takes it anyway), the call stays. */
    synchronized void windowHidden() {
        Grant waiting = cameraWait;
        cameraWait = null;
        if (waiting != null) {
            waiting.deny();
        }
        if (cameraOn) {
            cameraOn = false;
            phone.tellPage(CAMERA_OFF);
            try {
                phone.cameraService(false);
            } catch (RuntimeException e) {
                // the service goes on as it was: it is the microphone's too
            }
        }
    }

    /** The user said yes outside the page: to one call, or (null) to the next one. */
    synchronized void consent(String callId) {
        forgetConsent();
        consented = true;
        consentCall = callId;
        consentWait = timer.after(CONSENT_MS, () -> {
            synchronized (this) {
                consented = false;
            }
        });
    }

    private void forgetConsent() {
        consented = false;
        consentCall = null;
        consentWait = cancel(consentWait);
    }

    /** The answer to the host's question; one about an earlier question changes nothing. */
    synchronized void userAnswered(int asked, boolean yes) {
        if (state != State.CONFIRMING || asked != ticket) {
            return;
        }
        state = State.IDLE;
        Waiter invitation = inviting;
        inviting = null;
        if (invitation != null) {
            if (yes) {
                invitationOut = true; // the yes waits for the call the core opens
                invitation.ok();
            } else {
                invitation.no(Refusal.DECLINED);
            }
            return;
        }
        if (!yes) {
            boundCall = null;
            answer(Refusal.DECLINED);
            return;
        }
        proceed();
    }

    /** The page calls somebody; ok lets the invitation reach the core, and invited() must follow it. */
    synchronized void invite(String args, Waiter waiter) {
        if (state != State.IDLE) {
            waiter.no(Refusal.DECLINED); // one call, and one question, at a time
            return;
        }
        if (!phone.windowVisible()) {
            waiter.no(Refusal.HIDDEN);
            return;
        }
        forgetConsent();
        refused = null;
        state = State.CONFIRMING;
        inviting = waiter;
        phone.askUser(++ticket, args);
    }

    /** The call the invitation opened, or null when the core refused it. */
    synchronized void invited(String callId) {
        if (invitationOut && callId != null) {
            consent(callId);
        }
        invitationOut = false;
    }

    /** The user ends the call outside the page: the core leaves it and the page is told to. */
    synchronized void hangUp() {
        if (state == State.IDLE) {
            return;
        }
        phone.tellPage(PAGE_HANGUP);
        end(true, false);
        hangWait = cancel(hangWait);
        hangWait = timer.after(HANGUP_MS, () -> {
            synchronized (this) {
                hangWait = null;
                phone.dropPage(); // a page that did not leave still holds the microphone
            }
        });
    }

    /** An action of the call's notification; false when it is none of the gate's. */
    boolean action(String action) {
        if (!HANGUP.equals(action)) {
            return false;
        }
        hangUp();
        return true;
    }

    /** The page joins a call; ok lets the join reach the core, and joined() must follow it. */
    synchronized void join(String callId, Waiter waiter) {
        if (callId == null) {
            waiter.no(Refusal.DECLINED); // no yes is about a call nobody named
            return;
        }
        if (refused != null) {
            Refusal why = refused;
            refused = null;
            waiter.no(why);
            return;
        }
        if (state != State.IDLE && boundCall != null && !boundCall.equals(callId)) {
            // the user said yes to another call than the one the page joins
            end(false, false);
            waiter.no(Refusal.DECLINED);
            return;
        }
        want(callId, new Waiter() {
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

    private void want(String callId, Waiter waiter) {
        switch (state) {
            case IDLE:
                if (!phone.windowVisible()) {
                    waiter.no(Refusal.HIDDEN); // a microphone service starts from a window in front only
                    return;
                }
                waiting.add(waiter);
                // callId is null for the microphone only, which the page asks for before its join; that join
                // names its call and is held to the one the yes was about (boundCall)
                boolean said = consented && (callId == null || consentCall == null || consentCall.equals(callId));
                boundCall = said && consentCall != null ? consentCall : callId;
                if (said) {
                    forgetConsent(); // a yes counts for one call
                    proceed();
                } else {
                    // a script of the page asks as a press of a button does: only the host's dialog tells
                    state = State.CONFIRMING;
                    phone.askUser(++ticket, null);
                }
                break;
            case CONFIRMING:
                if (inviting != null) {
                    waiter.no(Refusal.DECLINED);
                    break;
                }
                waiting.add(waiter);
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

    private void proceed() {
        if (phone.micAllowed()) {
            begin();
        } else {
            state = State.ASKING;
            phone.askMic();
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
        refused = null;
        hangWait = cancel(hangWait);
        end(false, false);
    }

    /** The page's document is gone, and its media with it. */
    synchronized void pageGone() {
        refused = null;
        invitationOut = false;
        hangWait = cancel(hangWait);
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
        return state != State.IDLE && state != State.CONFIRMING;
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
        cameraOn = false;
        Grant cam = cameraWait;
        cameraWait = null;
        if (cam != null) {
            cam.deny();
        }
        boundCall = null;
        Waiter invitation = inviting;
        inviting = null;
        if (invitation != null) {
            invitation.no(Refusal.DECLINED);
        }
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
        if (was != State.IDLE && was != State.ASKING && was != State.CONFIRMING) {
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
