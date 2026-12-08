package org.echofog.android;

import java.util.Map;

/**
 * When the host tells the user of a new message. The binding says it with one fixed event that holds
 * nothing of the message; whether the chat is silenced or the message is the user's own is decided in
 * the core.
 */
final class Alerts {
    /** newMessageEvent of mobile/delivery.go, byte for byte. */
    static final String NEW_MESSAGE = "{\"kind\":\"message.new\",\"source\":\"chat\"}";
    /** newMentionEvent of the same file: the user is named, so it sounds even in a silenced chat. */
    static final String NEW_MENTION = "{\"kind\":\"message.new\",\"source\":\"chat\",\"loud\":true}";
    /** newRequestEvent of the same file. */
    static final String NEW_REQUEST = "{\"kind\":\"message.request\",\"source\":\"chat\"}";

    private Alerts() {}

    enum Notice {
        NONE,
        MESSAGE,
        MENTION,
        REQUEST
    }

    static Notice of(String event, boolean windowVisible) {
        if (windowVisible) {
            return Notice.NONE;
        }
        if (NEW_REQUEST.equals(event)) {
            return Notice.REQUEST;
        }
        // a message: the signal alone, or with its chat after it (mobile/notify.go)
        if (event == null || !event.startsWith("{\"kind\":\"message.new\",\"source\":\"chat\"")) {
            return Notice.NONE;
        }
        Map<String, String> fields = ChatNotices.parse(event);
        if (fields == null) {
            return Notice.NONE;
        }
        return "true".equals(fields.get("loud")) ? Notice.MENTION : Notice.MESSAGE;
    }
}
