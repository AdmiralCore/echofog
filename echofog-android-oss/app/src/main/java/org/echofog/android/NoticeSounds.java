package org.echofog.android;

/**
 * The sounds of the notification channels: one channel for each kind, each with its own sound from res/raw (rendered by
 * the generator of the window's sounds, so the phone sounds as the window does). The user changes a channel in the
 * system's settings. A channel keeps the sound it was made with, so a changed sound comes with a new channel id: the
 * old ids are listed to be deleted.
 */
final class NoticeSounds {
    static final String MESSAGES = "messages_v2";
    static final String MENTIONS = "mentions_v2";
    static final String RING = "ring_v2";

    static final String MESSAGE_RAW = "ef_message";
    static final String MENTION_RAW = "ef_mention";
    static final String RING_RAW = "ef_ring";

    /** The ids of the channels made by earlier builds, with the system's default sound: they are removed. */
    static final String[] OLD = {"messages", "mentions", "ring"};

    /** The vibration of an incoming call: a pause, then a buzz, repeating with the tune. */
    static final long[] RING_VIBRATION = {0, 500, 300, 500};

    private NoticeSounds() {}

    /** The address of a raw resource of the app: the system plays it for a channel. */
    static String uri(String packageName, String raw) {
        return "android.resource://" + packageName + "/raw/" + raw;
    }
}
