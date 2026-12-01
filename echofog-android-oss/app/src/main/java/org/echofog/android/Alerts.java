package org.echofog.android;

/**
 * When the host tells the user of a new message. The binding says it with one fixed event that holds
 * nothing of the message; whether the chat is silenced or the message is the user's own is decided in
 * the core.
 */
final class Alerts {
    /** newMessageEvent of mobile/delivery.go, byte for byte. */
    static final String NEW_MESSAGE = "{\"kind\":\"message.new\",\"source\":\"chat\"}";

    private Alerts() {}

    enum Notice {
        NONE,
        MESSAGE,
        REQUEST
    }

    static Notice of(String event, boolean windowVisible) {
        return Notice.NONE; // stub: the tests come first
    }

    static boolean announce(String event, boolean windowVisible) {
        return !windowVisible && NEW_MESSAGE.equals(event);
    }
}
