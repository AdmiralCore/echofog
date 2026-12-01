package org.echofog.android;

import java.net.URI;
import java.net.URISyntaxException;
import java.util.concurrent.Executor;
import java.util.concurrent.RejectedExecutionException;
import java.util.regex.Pattern;

/**
 * The host's end of the page's message port. The format is the one of
 * frontend/src/lib/android/bridge.js: lines "id, method, JSON array of arguments" and "open, url"
 * from the page; "ok, id, result", "err, id, text" and "event, JSON" to it.
 *
 * <p>Only a JSON array is passed to the core. The binding takes an array as a call of its allow
 * list and an object as one of its named commands, which are not for the page.
 */
final class Bridge {
    /** The binding takes 4 MiB of arguments; the rest is the number and the name. */
    static final int MAX_MESSAGE = (4 << 20) + 128;
    /** A longer address cannot be read in the dialog that asks about it. */
    static final int MAX_LINK = 2048;

    interface Core {
        String call(String method, String args) throws Exception;
    }

    interface Page {
        void post(String message);
    }

    interface Links {
        void open(String url);
    }

    interface Reply {
        void ok(String json);
    }

    /** What the page may ask of the host itself. */
    interface Host {
        void request(String name, Reply reply);
    }

    private static final Pattern ID = Pattern.compile("[1-9][0-9]{0,17}");
    private static final Pattern METHOD = Pattern.compile("[A-Za-z_][A-Za-z0-9_]{0,63}");
    private static final String OPEN = "open\n";

    private final Core core;
    private final Executor executor;
    private final Links links;

    Bridge(Core core, Executor executor, Links links, Host host) {
        this.core = core;
        this.executor = executor;
        this.links = links;
    }

    static String event(String json) {
        return "event\n" + json;
    }

    private static void ok(Page page, String id, String result) {
        page.post("ok\n" + id + "\n" + result);
    }

    private static void err(Page page, String id, String text) {
        page.post("err\n" + id + "\n" + text);
    }

    void onMessage(String message, Page page) {
        if (message == null) {
            return;
        }
        if (message.startsWith(OPEN)) {
            String url = message.substring(OPEN.length());
            if (url.length() <= MAX_LINK && isWebLink(url)) {
                links.open(url);
            }
            return;
        }
        int first = message.indexOf('\n');
        if (first < 0 || !ID.matcher(message.substring(0, Math.min(first, 32))).matches() || first > 32) {
            return; // nothing to answer to
        }
        String id = message.substring(0, first);
        int second = message.indexOf('\n', first + 1);
        if (second < 0) {
            return;
        }
        if (message.length() > MAX_MESSAGE) {
            err(page, id, "the call is too large");
            return;
        }
        String method = message.substring(first + 1, second);
        String args = message.substring(second + 1);
        if (!METHOD.matcher(method).matches()) {
            err(page, id, "bad method name");
            return;
        }
        if (!isArray(args)) {
            err(page, id, "the arguments are not a list");
            return;
        }
        try {
            executor.execute(() -> {
                String result;
                try {
                    result = core.call(method, args);
                } catch (RuntimeException e) {
                    err(page, id, "the call failed"); // its text may hold anything
                    return;
                } catch (Exception e) {
                    err(page, id, String.valueOf(e.getMessage()));
                    return;
                }
                ok(page, id, result);
            });
        } catch (RejectedExecutionException e) {
            err(page, id, "the app is busy");
        }
    }

    /** The first character the binding will look at, after the white space it trims. */
    private static boolean isArray(String args) {
        for (int i = 0; i < args.length(); i++) {
            char c = args.charAt(i);
            if (c != ' ' && c != '\t' && c != '\r' && c != '\n') {
                return c == '[';
            }
        }
        return false;
    }

    /** A link the system browser may get: http or https of another site. */
    static boolean isWebLink(String url) {
        try {
            URI u = new URI(url);
            String scheme = u.getScheme();
            return ("http".equalsIgnoreCase(scheme) || "https".equalsIgnoreCase(scheme))
                    && u.getHost() != null && !Assets.HOST.equalsIgnoreCase(u.getHost());
        } catch (URISyntaxException e) {
            return false;
        }
    }
}
