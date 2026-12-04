package org.echofog.android;

import java.util.Collection;

/** Where the sound of a call goes: a headset when there is one, else the earpiece; the speaker on request. */
final class AudioRoute {
    /** In the order they are taken without a request. */
    enum Kind {
        BLUETOOTH,
        WIRED,
        EARPIECE,
        SPEAKER
    }

    private AudioRoute() {}

    /** One of the kinds the phone has, or null when it names none. */
    static Kind pick(Collection<Kind> have, boolean speakerWanted) {
        if (speakerWanted && have.contains(Kind.SPEAKER)) {
            return Kind.SPEAKER;
        }
        for (Kind k : Kind.values()) {
            if (have.contains(k)) {
                return k;
            }
        }
        return null;
    }
}
