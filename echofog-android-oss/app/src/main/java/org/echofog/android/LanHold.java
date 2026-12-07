package org.echofog.android;

/**
 * What the phone remembers for contacts nearby (auto-lan.md section 8): whether multicast is to be let in, and
 * which networks ask to sign in on a page.
 */
final class LanHold {
    /** The core has a socket of nearby contacts open, or not. */
    void listening(boolean open) {}

    /** Multicast is let in, which costs battery: for open sockets, while the app is on screen. */
    boolean multicast(boolean visible) {
        return false;
    }

    /** What the system says of a network; it may say it before it names the network's addresses. */
    void signIn(Object network, boolean asks) {}

    boolean signIn(Object network) {
        return false;
    }

    void lost(Object network) {}
}
