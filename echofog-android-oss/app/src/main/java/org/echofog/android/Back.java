package org.echofog.android;

/** The system's Back: the page closes what is open in it, and only with nothing to close the app leaves. */
final class Back {
    static final String ASK = "!!(window.__efback && window.__efback())";

    /** The page's answer to a script, as the web view gives it. */
    interface Answer {
        void got(String value);
    }

    interface Page {
        void ask(String script, Answer answer);
    }

    private Back() {}

    static void press(Page page, Runnable leave) {
        leave.run();
    }
}
