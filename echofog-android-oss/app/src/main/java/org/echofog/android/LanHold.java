package org.echofog.android;

import java.util.HashSet;
import java.util.Set;

/**
 * What the phone remembers for contacts nearby (auto-lan.md section 8): whether multicast is to be let in, and
 * which networks ask to sign in on a page.
 */
final class LanHold {
    private final Set<Object> signIn = new HashSet<>();
    private boolean listening;

    /** The core has a socket of nearby contacts open, or not. */
    void listening(boolean open) {
        listening = open;
    }

    /** Multicast is let in, which costs battery: for open sockets, while the app is on screen. */
    boolean multicast(boolean visible) {
        return listening && visible;
    }

    /** What the system says of a network; it may say it before it names the network's addresses. */
    void signIn(Object network, boolean asks) {
        if (asks) {
            signIn.add(network);
        } else {
            signIn.remove(network);
        }
    }

    boolean signIn(Object network) {
        return signIn.contains(network);
    }

    void lost(Object network) {
        signIn.remove(network);
    }
}
