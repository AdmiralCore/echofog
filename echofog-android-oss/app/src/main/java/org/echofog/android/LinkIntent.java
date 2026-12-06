package org.echofog.android;

import java.util.Locale;

/**
 * An echofog:// link that another app opened with VIEW. The host only carries it: the window shows what
 * it is and asks, and nothing is done before the person presses a button there. So what the host takes
 * is narrow (the scheme, plain printable ASCII without quotes or backslashes, a bounded length), and
 * what it cannot read is dropped without an answer.
 */
final class LinkIntent {
    static final String VIEW = "android.intent.action.VIEW";
    /** The window takes a v2 card link of this size (frontend lib/links.js MAX_LINK). */
    static final int MAX = 16 * 1024;
    private static final String PREFIX = "echofog://";

    private String waiting = "";

    /** The link the intent carries, or null: a VIEW action, the echofog:// scheme and a plain text. */
    static String of(String action, String data) {
        if (!VIEW.equals(action) || data == null || data.length() <= PREFIX.length() || data.length() > MAX) {
            return null;
        }
        if (!data.substring(0, PREFIX.length()).toLowerCase(Locale.ROOT).equals(PREFIX)) {
            return null;
        }
        for (int i = 0; i < data.length(); i++) {
            char c = data.charAt(i);
            if (c <= ' ' || c >= 0x7f || c == '"' || c == '\\') {
                return null; // it goes into the page as a JSON string, and the dialog has to show it whole
            }
        }
        return data;
    }

    /** Keeps the link of an intent for the window; a repeat replaces it, junk changes nothing. */
    synchronized boolean offer(String action, String data) {
        String link = of(action, data);
        if (link == null) {
            return false;
        }
        waiting = link;
        return true;
    }

    /** The link that waits for the window, once; "" when there is none. */
    synchronized String take() {
        String link = waiting;
        waiting = "";
        return link;
    }
}
