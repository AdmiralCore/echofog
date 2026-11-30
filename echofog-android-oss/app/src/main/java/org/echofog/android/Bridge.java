package org.echofog.android;

import java.util.concurrent.Executor;

/** Stub: the tests come first. */
final class Bridge {
    static final int MAX_MESSAGE = (4 << 20) + 128;

    interface Core {
        String call(String method, String args) throws Exception;
    }

    interface Page {
        void post(String message);
    }

    interface Links {
        void open(String url);
    }

    Bridge(Core core, Executor executor, Links links) {}

    void onMessage(String message, Page page) {}

    static String event(String json) {
        return "";
    }
}
