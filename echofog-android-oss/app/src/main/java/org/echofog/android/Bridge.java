package org.echofog.android;

import java.net.URI;
import java.net.URISyntaxException;
import java.util.Arrays;
import java.util.List;
import java.util.concurrent.Executor;
import java.util.concurrent.RejectedExecutionException;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.function.Consumer;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * The host's end of the page's message port. The format is the one of
 * frontend/src/lib/android/bridge.js: lines "id, method, JSON array of arguments", "open, url" and
 * "host, id, request" from the page; "ok, id, result", "err, id, text" and "event, JSON" to it.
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

    /** The user's answer to a question of the host; it counts once. */
    interface Confirmation {
        void yes();

        /** Refuses the call with a text for the page. */
        void no(String text);
    }

    /** The result of the user's choice of a file; it counts once. */
    interface Pick {
        /** The copy of the file in the outbox, "folder/name". */
        void file(String rel);

        /** Nothing was chosen, or the user said no: nothing goes. */
        void none();

        /** Refuses the call with a text for the page. */
        void no(String text);
    }

    /** The result of the user's choice of several files (an album); it counts once. */
    interface PickMany {
        /** The copies in the outbox, "folder/name", and the size of each. */
        void files(List<String> rels, List<Long> sizes);

        /** Nothing was chosen: nothing goes. */
        void none();

        /** Refuses the call with a text for the page. */
        void no(String text);
    }

    /** What the page may ask of the host itself, and what the host confirms for it. */
    interface Host {
        void request(String name, Reply reply);

        /** Asks the user about a call before it reaches the core. A host with no dialog refuses. */
        default void confirm(String method, String args, Confirmation answer) {
            answer.no("this needs the user's yes");
        }

        /** The page calls somebody: the user is asked first. A host without calls refuses. */
        default void callInvite(String args, Confirmation answer) {
            answer.no("calls are not here");
        }

        /** The call the invitation opened, or null when the core refused it. */
        default void callInvited(String callId) {}

        /** The page joins a call (or accepts one). A host without calls refuses. */
        default void callJoin(String callId, Confirmation answer) {
            answer.no("calls are not here");
        }

        /** Whether the core joined, after a yes to callJoin. */
        default void callJoined(boolean ok) {}

        /** The page says yes to a new device of the account: the host first asks who holds the phone. */
        default void proveOwner(Confirmation answer) {
            answer.no("this needs the owner of the phone");
        }

        /** The same before the account is taken over (1052); a phone with no screen lock cannot. */
        default void proveTakeOver(Confirmation answer) {
            answer.no("this needs the owner of the phone");
        }

        /** The page leaves its call. */
        default void callLeft() {}

        /**
         * The page wants to send a file to a contact (group false, id its node) or to a space. The host lets the
         * user choose, copies, asks, and answers the pick. A host without a file dialog refuses.
         */
        default void pickFile(boolean group, String id, Pick pick) {
            pick.no("files are not here");
        }

        /**
         * The page names the chat that gets the next file another app shared (PHONE-SHARE-IN-1). The host takes the next
         * address it kept, copies the file, asks, and answers; none() means no file is left or the user said no.
         */
        default void pickShared(boolean group, String id, Pick pick) {
            pick.no("files are not here");
        }

        /**
         * The page wants to choose files for an album of a chat (a contact's node, or a space). The host lets the
         * user choose several, copies them and answers; the album is asked about when the page sends it.
         */
        default void pickFiles(boolean group, String id, PickMany pick) {
            pick.no("files are not here");
        }

        /** The page sends an album of count copies to the chat: the user is asked first. */
        default void confirmAlbum(boolean group, String id, int count, Confirmation answer) {
            answer.no("this needs the user's yes");
        }

        /**
         * The page wants to keep the text of a message as a file where the user chooses. file(name) tells which
         * file it was; none() means cancelled.
         */
        default void saveText(String name, String text, Pick pick) {
            pick.no("files are not here");
        }

        /**
         * The page wants to keep a received file where the user chooses (the transfer id). The host asks the core
         * where the file lies, lets the user choose the place and copies; none() means done or cancelled.
         */
        default void saveFile(String id, Pick pick) {
            pick.no("files are not here");
        }

        /**
         * The page wants to keep or share the log ("logs") or the connection report ("report"). The core makes the file
         * from its own text, the user chooses what to do with it; file(name) tells the page which file it was.
         */
        default void saveExport(String kind, Pick pick) {
            pick.no("files are not here");
        }

        /**
         * The page wants a copy of the account kept where the user chooses (ACCOUNT-EXPORT-PHONE-1). The password is the
         * page's JSON string, passed to the core and nowhere else. file(name) tells which file was kept.
         */
        default void saveAccount(String passwordLiteral, Pick pick) {
            pick.no("files are not here");
        }

        /**
         * The page wants to open a copy of the account: the user chooses a file, the host copies it into the outbox and
         * answers its name "folder/name"; the page gives that name to the core, which reads and removes it.
         */
        default void pickAccount(Pick pick) {
            pick.no("files are not here");
        }
    }

    private static final Pattern ID = Pattern.compile("[1-9][0-9]{0,17}");
    private static final Pattern METHOD = Pattern.compile("[A-Za-z_][A-Za-z0-9_]{0,63}");
    // the first argument, when it is a string with nothing to unescape
    private static final Pattern FIRST_STRING = Pattern.compile("^\\s*\\[\\s*\"([^\"\\\\]*)\"\\s*[,\\]]");
    // The arguments of the calls the host decides about, as the page's adapter writes them. The host has no JSON
    // parser of its own, so what is not exactly this (an escape, another count) is refused: the core would read
    // a name the host did not.
    private static final Pattern ONE_STRING = Pattern.compile("\\s*\\[\\s*\"[^\"\\\\]+\"\\s*]\\s*");
    private static final Pattern JOIN =
            Pattern.compile("\\s*\\[\\s*\"([^\"\\\\]+)\"\\s*,\\s*\"[^\"\\\\]*\"\\s*]\\s*");
    // the chat a file is chosen for: a contact, or a space with its channel and thread (plain strings, as above)
    private static final Pattern PICK_CONTACT = Pattern.compile("\\s*\\[\\s*\"([^\"\\\\]+)\"\\s*]\\s*");
    private static final Pattern PICK_SPACE =
            Pattern.compile("\\s*\\[\\s*\"([^\"\\\\]+)\"\\s*,\\s*\"([^\"\\\\]*)\"\\s*,\\s*\"([^\"\\\\]*)\"\\s*]\\s*");
    // PickFiles: the kind of chat and its id
    private static final Pattern PICK_MANY = Pattern.compile("\\s*\\[\\s*\"(dm|group)\"\\s*,\\s*\"([^\"\\\\]+)\"\\s*]\\s*");
    // SendPickedAlbum: kind, chat, channel, thread, the names of the copies, and the caption as a JSON string, which is
    // passed on as it is (the core reads it, the host does not need to)
    private static final Pattern ALBUM = Pattern.compile("\\s*\\[\\s*\"(dm|group)\"\\s*,\\s*\"([^\"\\\\]+)\"\\s*,\\s*\"([^\"\\\\]*)\"\\s*,\\s*\"([^\"\\\\]*)\"\\s*,\\s*\\[([^\\]]*)]\\s*,\\s*(\"(?:[^\"\\\\\\u0000-\\u001f]|\\\\[^\\u0000-\\u001f])*\")\\s*]\\s*");
    private static final Pattern TOKEN = Pattern.compile("\\s*\"([^\"\\\\]+)\"\\s*");
    private static final int MAX_ALBUM = 10;
    // SendPickedFile (a contact, the copy) and SendPickedGroupFile (a space, its channel and thread, the copy)
    private static final Pattern PICKED_ONE = Pattern.compile("\\s*\\[\\s*\"([^\"\\\\]+)\"\\s*,\\s*\"([^\"\\\\]+)\"\\s*]\\s*");
    private static final Pattern PICKED_ONE_SPACE = Pattern.compile("\\s*\\[\\s*\"([^\"\\\\]+)\"\\s*,\\s*\"([^\"\\\\]*)\"\\s*,\\s*\"([^\"\\\\]*)\"\\s*,\\s*\"([^\"\\\\]+)\"\\s*]\\s*");
    // SaveTextFile: a suggested name and the text, both as JSON strings
    private static final Pattern SAVE_TEXT = Pattern.compile("\\s*\\[\\s*\"([^\"\\\\]{0,200})\"\\s*,\\s*(\"(?:[^\"\\\\\\u0000-\\u001f]|\\\\[^\\u0000-\\u001f])*\")\\s*]\\s*");
    // AccountCopySave: the password of the copy, one JSON string
    private static final Pattern ONE_JSON_STRING = Pattern.compile("\\s*\\[\\s*(\"(?:[^\"\\\\\\u0000-\\u001f]|\\\\[^\\u0000-\\u001f])*\")\\s*]\\s*");
    // LinkDeviceConfirm on a phone: the answer, the digits typed from the new device, and no password (there is none)
    private static final Pattern LINK_ANSWER = Pattern.compile("\\s*\\[\\s*(true|false)\\s*,\\s*\"[0-9 ]{0,7}\"\\s*,\\s*\"\"\\s*]\\s*");
    // TakeOverAccount on a phone: no password (there is none)
    private static final Pattern TAKE_OVER = Pattern.compile("\\s*\\[\\s*\"\"\\s*]\\s*");
    private static final Pattern NO_ARGS = Pattern.compile("\\s*\\[\\s*]\\s*");
    private static final String UNREAD = "the call is not named plainly";
    private static final Pattern CALL_ID = Pattern.compile("\"callId\"\\s*:\\s*\"([^\"\\\\]+)\"");
    private static final String OPEN = "open\n";
    private static final String HOST = "host\n";
    // what changes how the app reaches the network, or dials a node the caller names and lets it
    // in: a script in the page must not do it by itself (docs/design/android-client.md §2.5)
    private static final List<String> CONFIRMED =
            Arrays.asList("SetCountry", "AddBootstrapNode", "RemoveBootstrapNode", "AddContactByKey",
                    "JoinInvite", "AcceptMessageRequest", "JoinGroup", "TransferGroupOwnership",
                    "RevokeContactLink", "LeaveGroup", "RemoveGroupMember", "AddContactFromSpace");
    // letting the members of the spaces add this account is confirmed too; closing that is not
    private static final String LET_ADD = "SetAllowContactFromSpaces";
    private static final Pattern SWITCH_OFF = Pattern.compile("\\s*\\[\\s*false\\s*]\\s*");
    // there is no request that grants anything: consent is given in the host's own dialog
    private static final List<String> HOST_REQUESTS =
            Arrays.asList("connection", "connection.ask", "connection.off", "call.speaker", "call.earpiece",
                    "call.accepted", "call.route", "avatar.pick", "link.start", "voice.arm", "voice.done",
                    "app.settings", "share.start", "share.drop");

    private final Core core;
    private final Executor executor;
    private final Links links;
    private final Host host;

    Bridge(Core core, Executor executor, Links links, Host host) {
        this.core = core;
        this.executor = executor;
        this.links = links;
        this.host = host;
    }

    private void onHostRequest(String rest, Page page) {
        int end = rest.indexOf('\n');
        if (end < 0 || end > 32 || !ID.matcher(rest.substring(0, end)).matches()) {
            return;
        }
        String id = rest.substring(0, end);
        String name = rest.substring(end + 1);
        if (!HOST_REQUESTS.contains(name)) {
            err(page, id, "unknown request");
            return;
        }
        host.request(name, json -> ok(page, id, json));
    }

    /** The first argument of a call when it is a plain string, else null. */
    static String firstString(String args) {
        Matcher m = FIRST_STRING.matcher(args);
        return m.find() ? m.group(1) : null;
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
        if (message.startsWith(HOST)) {
            onHostRequest(message.substring(HOST.length()), page);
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
        if ("LinkDeviceConfirm".equals(method)) {
            // a yes hands the account to a new device: whoever in the page called, the phone asks who holds it
            Matcher answer = LINK_ANSWER.matcher(args);
            if (!answer.matches()) {
                err(page, id, UNREAD);
                return;
            }
            if ("true".equals(answer.group(1))) {
                host.proveOwner(once(page, id, method, args, result -> {}));
                return;
            }
        }
        if ("TakeOverAccount".equals(method)) {
            // it removes every other device of the account: only for somebody the phone knows as its owner
            if (!TAKE_OVER.matcher(args).matches()) {
                err(page, id, UNREAD);
                return;
            }
            host.proveTakeOver(once(page, id, method, args, result -> {}));
            return;
        }
        if ("InviteToCall".equals(method)) {
            // ringing somebody is the user's act: the host asks, whatever in the page called
            if (!ONE_STRING.matcher(args).matches()) {
                err(page, id, UNREAD); // the question could not say who is called
                return;
            }
            host.callInvite(args, once(page, id, method, args, result -> host.callInvited(callId(result))));
            return;
        }
        if ("JoinRoom".equals(method)) {
            // the host makes the phone ready for a call first: the user's yes, the microphone and its service
            Matcher join = JOIN.matcher(args);
            if (!join.matches()) {
                err(page, id, UNREAD); // the yes said to one call must not go to a call the host cannot name
                return;
            }
            host.callJoin(join.group(1), once(page, id, method, args, result -> host.callJoined(result != null)));
            return;
        }
        if ("PickAndSendFile".equals(method) || "PickAndSendGroupFile".equals(method)) {
            pickFile("PickAndSendGroupFile".equals(method), false, page, id, args);
            return;
        }
        if ("SendSharedFile".equals(method) || "SendSharedGroupFile".equals(method)) {
            pickFile("SendSharedGroupFile".equals(method), true, page, id, args);
            return;
        }
        if ("ExportLogs".equals(method) || "SaveConnectionReport".equals(method)) {
            // the text is the core's own: whatever the page sends with the call is not read, so nothing of the page's
            // reaches a file or a share
            AtomicBoolean answered = new AtomicBoolean();
            host.saveExport("ExportLogs".equals(method) ? "logs" : "report", new Pick() {
                @Override
                public void file(String name) {
                    if (answered.compareAndSet(false, true)) {
                        ok(page, id, name.matches("[A-Za-z0-9._-]{1,80}") ? "\"" + name + "\"" : "null");
                    }
                }

                @Override
                public void none() {
                    if (answered.compareAndSet(false, true)) {
                        ok(page, id, "null");
                    }
                }

                @Override
                public void no(String text) {
                    if (answered.compareAndSet(false, true)) {
                        err(page, id, text);
                    }
                }
            });
            return;
        }
        if ("AccountCopySave".equals(method)) {
            // the password goes to the core by the host's own call; the file is kept where the user chooses
            Matcher m = ONE_JSON_STRING.matcher(args);
            if (!m.matches()) {
                err(page, id, UNREAD);
                return;
            }
            AtomicBoolean answered = new AtomicBoolean();
            host.saveAccount(m.group(1), new Pick() {
                @Override
                public void file(String name) {
                    if (answered.compareAndSet(false, true)) {
                        ok(page, id, name.matches("[A-Za-z0-9._-]{1,80}") ? "\"" + name + "\"" : "\"\"");
                    }
                }

                @Override
                public void none() {
                    if (answered.compareAndSet(false, true)) {
                        ok(page, id, "\"\""); // the desktop answers "" when the dialog was closed
                    }
                }

                @Override
                public void no(String text) {
                    if (answered.compareAndSet(false, true)) {
                        err(page, id, text);
                    }
                }
            });
            return;
        }
        if ("AccountCopyPick".equals(method)) {
            if (!NO_ARGS.matcher(args).matches()) {
                err(page, id, UNREAD);
                return;
            }
            AtomicBoolean answered = new AtomicBoolean();
            host.pickAccount(new Pick() {
                @Override
                public void file(String rel) {
                    if (answered.compareAndSet(false, true)) {
                        // the name of a copy of the app, never an address of the system
                        if (OutboxCopy.isCopyName(rel)) {
                            ok(page, id, "\"" + rel + "\"");
                        } else {
                            err(page, id, "the file is not a copy of the app");
                        }
                    }
                }

                @Override
                public void none() {
                    if (answered.compareAndSet(false, true)) {
                        ok(page, id, "\"\"");
                    }
                }

                @Override
                public void no(String text) {
                    if (answered.compareAndSet(false, true)) {
                        err(page, id, text);
                    }
                }
            });
            return;
        }
        if ("PickFiles".equals(method)) {
            pickFiles(page, id, args);
            return;
        }
        if ("SendPickedAlbum".equals(method)) {
            sendAlbum(page, id, args);
            return;
        }
        if ("SendPickedFile".equals(method) || "SendPickedGroupFile".equals(method)) {
            sendPicked("SendPickedGroupFile".equals(method), page, id, args);
            return;
        }
        if ("SaveTextFile".equals(method)) {
            // the user's own text goes to a file the user places: the host asks for the place, the page only offers text
            Matcher m = SAVE_TEXT.matcher(args);
            if (!m.matches()) {
                err(page, id, UNREAD);
                return;
            }
            AtomicBoolean answered = new AtomicBoolean();
            host.saveText(m.group(1), m.group(2), new Pick() {
                @Override
                public void file(String name) {
                    if (answered.compareAndSet(false, true)) {
                        ok(page, id, name.matches("[A-Za-z0-9._-]{1,80}") ? "\"" + name + "\"" : "\"\"");
                    }
                }

                @Override
                public void none() {
                    if (answered.compareAndSet(false, true)) {
                        ok(page, id, "\"\""); // the desktop answers "" when the dialog was closed
                    }
                }

                @Override
                public void no(String text) {
                    if (answered.compareAndSet(false, true)) {
                        err(page, id, text);
                    }
                }
            });
            return;
        }
        if ("ShowTransferFile".equals(method)) {
            // keeping a received file is the host's: its path never reaches the page, the user chooses the place
            Matcher one = PICK_CONTACT.matcher(args);
            if (!one.matches()) {
                err(page, id, UNREAD);
                return;
            }
            AtomicBoolean answered = new AtomicBoolean();
            host.saveFile(one.group(1), new Pick() {
                @Override
                public void file(String rel) {
                    no("not a file to send");
                }

                @Override
                public void none() {
                    if (answered.compareAndSet(false, true)) {
                        ok(page, id, "null");
                    }
                }

                @Override
                public void no(String text) {
                    if (answered.compareAndSet(false, true)) {
                        err(page, id, text);
                    }
                }
            });
            return;
        }
        if ("LeaveRoom".equals(method)) {
            host.callLeft(); // whatever the core answers, the page's call is over
        }
        boolean asked = CONFIRMED.contains(method) || LET_ADD.equals(method) && !SWITCH_OFF.matcher(args).matches();
        if (!asked) {
            submit(page, id, method, args, result -> {});
            return;
        }
        host.confirm(method, args, once(page, id, method, args, result -> {}));
    }

    /**
     * The page wants to send a file: the host lets the user choose and copies it; only the name of the copy is told
     * to the core, by the command the page cannot call.
     */
    private void pickFile(boolean group, boolean shared, Page page, String id, String args) {
        Matcher m = (group ? PICK_SPACE : PICK_CONTACT).matcher(args);
        if (!m.matches()) {
            err(page, id, UNREAD);
            return;
        }
        String chat = m.group(1);
        String target = group
                ? "\"group\":\"" + chat + "\",\"channel\":\"" + m.group(2) + "\",\"thread\":\"" + m.group(3) + "\""
                : "\"contact\":\"" + chat + "\"";
        AtomicBoolean answered = new AtomicBoolean();
        Pick pick = new Pick() {
            @Override
            public void file(String rel) {
                if (!answered.compareAndSet(false, true)) {
                    return;
                }
                if (!OutboxCopy.isCopyName(rel)) {
                    err(page, id, "the file is not a copy of the app");
                    return;
                }
                submit(page, id, "file_send", "{" + target + ",\"file\":\"" + rel + "\"}", result -> {});
            }

            @Override
            public void none() {
                if (answered.compareAndSet(false, true)) {
                    ok(page, id, "null");
                }
            }

            @Override
            public void no(String text) {
                if (answered.compareAndSet(false, true)) {
                    err(page, id, text);
                }
            }
        };
        if (shared) {
            host.pickShared(group, chat, pick);
        } else {
            host.pickFile(group, chat, pick);
        }
    }

    /**
     * The page wants to choose files for an album: the host lets the user choose, copies them to the outbox and
     * answers the names of the copies, which the page gives back to SendPickedAlbum. The page is told a name and a
     * size for each, never a path.
     */
    private void pickFiles(Page page, String id, String args) {
        Matcher m = PICK_MANY.matcher(args);
        if (!m.matches()) {
            err(page, id, UNREAD);
            return;
        }
        boolean group = "group".equals(m.group(1));
        AtomicBoolean answered = new AtomicBoolean();
        host.pickFiles(group, m.group(2), new PickMany() {
            @Override
            public void files(List<String> rels, List<Long> sizes) {
                if (!answered.compareAndSet(false, true)) {
                    return;
                }
                StringBuilder out = new StringBuilder("[");
                for (int i = 0; i < rels.size(); i++) {
                    String rel = rels.get(i);
                    if (!OutboxCopy.isCopyName(rel) || sizes.size() != rels.size()) {
                        err(page, id, "the file is not a copy of the app");
                        return;
                    }
                    out.append(i == 0 ? "" : ",").append("{\"token\":\"").append(rel).append("\",\"name\":\"")
                            .append(rel.substring(rel.indexOf('/') + 1)).append("\",\"size\":")
                            .append(Math.max(0, sizes.get(i))).append('}');
                }
                ok(page, id, out.append(']').toString());
            }

            @Override
            public void none() {
                if (answered.compareAndSet(false, true)) {
                    ok(page, id, "null");
                }
            }

            @Override
            public void no(String text) {
                if (answered.compareAndSet(false, true)) {
                    err(page, id, text);
                }
            }
        });
    }

    /** The page sends one copy it was given by PickFiles: the same question as for an album, with one file. */
    private void sendPicked(boolean group, Page page, String id, String args) {
        Matcher m = (group ? PICKED_ONE_SPACE : PICKED_ONE).matcher(args);
        String rel = m.matches() ? m.group(group ? 4 : 2) : null;
        if (rel == null || !OutboxCopy.isCopyName(rel)) {
            err(page, id, UNREAD);
            return;
        }
        String chat = m.group(1);
        String target = group
                ? "\"group\":\"" + chat + "\",\"channel\":\"" + m.group(2) + "\",\"thread\":\"" + m.group(3) + "\""
                : "\"contact\":\"" + chat + "\"";
        String command = "{" + target + ",\"file\":\"" + rel + "\"}";
        host.confirmAlbum(group, chat, 1, new Confirmation() {
            private final AtomicBoolean answered = new AtomicBoolean();

            @Override
            public void yes() {
                if (answered.compareAndSet(false, true)) {
                    submit(page, id, "file_send", command, result -> {});
                }
            }

            @Override
            public void no(String text) {
                if (answered.compareAndSet(false, true)) {
                    err(page, id, text);
                }
            }
        });
    }

    /**
     * The page sends the album of the copies it was given: the host asks the user, and the core is told by the
     * command the page cannot call. The names are read here one by one: each must be a copy as the outbox makes them.
     */
    private void sendAlbum(Page page, String id, String args) {
        Matcher m = ALBUM.matcher(args);
        if (!m.matches()) {
            err(page, id, UNREAD);
            return;
        }
        List<String> rels = new java.util.ArrayList<>();
        String listed = m.group(5).trim();
        if (!listed.isEmpty()) {
            for (String part : listed.split(",", -1)) {
                Matcher t = TOKEN.matcher(part);
                if (!t.matches() || !OutboxCopy.isCopyName(t.group(1)) || rels.contains(t.group(1))) {
                    err(page, id, UNREAD);
                    return;
                }
                rels.add(t.group(1));
            }
        }
        if (rels.size() < 2 || rels.size() > MAX_ALBUM) {
            err(page, id, "an album is 2 to " + MAX_ALBUM + " files");
            return;
        }
        boolean group = "group".equals(m.group(1));
        String chat = m.group(2);
        String target = group
                ? "\"group\":\"" + chat + "\",\"channel\":\"" + m.group(3) + "\",\"thread\":\"" + m.group(4) + "\""
                : "\"contact\":\"" + chat + "\"";
        StringBuilder files = new StringBuilder("[");
        for (int i = 0; i < rels.size(); i++) {
            files.append(i == 0 ? "" : ",").append('"').append(rels.get(i)).append('"');
        }
        String command = "{" + target + ",\"files\":" + files.append(']') + ",\"caption\":" + m.group(6) + "}";
        host.confirmAlbum(group, chat, rels.size(), new Confirmation() {
            private final AtomicBoolean answered = new AtomicBoolean();

            @Override
            public void yes() {
                if (answered.compareAndSet(false, true)) {
                    submit(page, id, "album_send", command, result -> {});
                }
            }

            @Override
            public void no(String text) {
                if (answered.compareAndSet(false, true)) {
                    err(page, id, text);
                }
            }
        });
    }

    /** The host's answer about a call of the page: it counts once. */
    private Confirmation once(Page page, String id, String method, String args, Consumer<String> done) {
        AtomicBoolean answered = new AtomicBoolean();
        return new Confirmation() {
            @Override
            public void yes() {
                if (answered.compareAndSet(false, true)) {
                    submit(page, id, method, args, done);
                }
            }

            @Override
            public void no(String text) {
                if (answered.compareAndSet(false, true)) {
                    err(page, id, text);
                }
            }
        };
    }

    private static String callId(String result) {
        Matcher m = result == null ? null : CALL_ID.matcher(result);
        return m != null && m.find() ? m.group(1) : null;
    }

    /** done is given the core's answer, or null when the call failed. */
    private void submit(Page page, String id, String method, String args, Consumer<String> done) {
        try {
            executor.execute(() -> {
                String result;
                try {
                    result = core.call(method, args);
                } catch (RuntimeException e) {
                    done.accept(null);
                    err(page, id, "the call failed"); // its text may hold anything
                    return;
                } catch (Exception e) {
                    done.accept(null);
                    err(page, id, String.valueOf(e.getMessage()));
                    return;
                }
                done.accept(String.valueOf(result));
                ok(page, id, result);
            });
        } catch (RejectedExecutionException e) {
            done.accept(null);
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
