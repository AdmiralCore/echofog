package org.echofog.android;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.content.ClipData;
import android.content.Intent;
import android.database.Cursor;
import android.net.Uri;
import android.provider.OpenableColumns;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import java.util.concurrent.Executor;
import java.util.concurrent.RejectedExecutionException;
import org.json.JSONArray;
import org.json.JSONObject;

/**
 * The host's side of files: the user's choice of a file to send (the system's own picker, with no permission to the
 * storage), the copy of it into the outbox of the app, the question about the chat, and the keeping of a received
 * file where the user chooses. The page names a chat or a transfer and nothing else: the address the system gives
 * for a file, and the places of the app's files, stay here.
 */
final class FileHost {
    static final int PICK = 4101;
    static final int SAVE = 4102;
    static final int PICK_MANY = 4103;
    static final int SAVE_TEXT = 4104;
    static final int PICK_ACCOUNT = 4105;
    /** The most a copy of an account may weigh: the core reads no more. */
    static final long ACCOUNT_LIMIT = 16L << 20;
    private static final int MAX_ALBUM = 10;

    private final Activity activity;
    private final Executor work;
    private final Bridge.Core core;
    private Bridge.Pick picking; // the pick that waits for the system's picker, or for the copy
    private boolean group;
    private String chat;
    private Bridge.PickMany pickingMany; // the choice of the files of an album, while the picker or the copying waits
    private String savingText; // the text to keep while the system's dialog for the place is shown
    private String saving; // the file to keep, while the system's dialog for the place is shown
    private AlertDialog asked;
    private String exportName; // the log or the report made for keeping or sharing, while the choice is shown
    private boolean dropSaved; // the file kept is a copy of the account: it is deleted when the keeping is over

    FileHost(Activity activity, Executor work, Bridge.Core core) {
        this.activity = activity;
        this.work = work;
        this.core = core;
    }

    private String text(int id, Object... args) {
        return activity.getString(id, args);
    }

    private boolean busy() {
        return picking != null || saving != null || pickingMany != null || savingText != null || asked != null;
    }

    /**
     * Several files for an album of a chat: the system's picker with a multiple choice, then one copy each in the outbox.
     * What goes wrong with any of them leaves no copy of the album. Called on the main thread.
     */
    void pickMany(boolean group, String id, Bridge.PickMany pick) {
        if (busy()) {
            pick.no(text(R.string.file_busy));
            return;
        }
        pickingMany = pick;
        Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*")
                .putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
        try {
            activity.startActivityForResult(intent, PICK_MANY);
        } catch (ActivityNotFoundException e) {
            pickingMany = null;
            pick.no(text(R.string.file_no_picker));
        }
    }

    /** The page sends an album of count copies: the user is asked, by the name of the chat. Called on the main thread. */
    void confirmAlbum(boolean toGroup, String id, int count, Bridge.Confirmation answer) {
        if (busy()) {
            answer.no(text(R.string.file_busy));
            return;
        }
        try {
            work.execute(() -> {
                String label = chatName(toGroup, id);
                activity.runOnUiThread(() -> question(count == 1 ? text(R.string.file_one_ask, label) : text(R.string.file_album_ask, count, label), answer::yes,
                        () -> answer.no(text(R.string.confirm_cancelled))));
            });
        } catch (RejectedExecutionException e) {
            answer.no(text(R.string.file_busy));
        }
    }

    /**
     * The text of a message kept as a file: the system's dialog for the place, then the text written there. The name
     * and the text are JSON string literals as the page wrote them. Called on the main thread.
     */
    void saveText(String name, String literal, Bridge.Pick pick) {
        if (busy()) {
            pick.no(text(R.string.file_busy));
            return;
        }
        String body;
        try {
            body = new JSONArray("[" + literal + "]").getString(0);
        } catch (Exception e) {
            pick.no(text(R.string.file_failed));
            return;
        }
        String clean = OutboxCopy.cleanName(name);
        picking = pick;
        savingText = body;
        Intent intent = new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                .setType("text/plain").putExtra(Intent.EXTRA_TITLE, clean.endsWith(".txt") ? clean : clean + ".txt");
        try {
            activity.startActivityForResult(intent, SAVE_TEXT);
        } catch (ActivityNotFoundException e) {
            end().no(text(R.string.file_no_picker));
        }
    }

    /** Called on the main thread. */
    void pick(boolean group, String id, Bridge.Pick pick) {
        if (busy()) {
            pick.no(text(R.string.file_busy));
            return;
        }
        picking = pick;
        this.group = group;
        this.chat = id;
        Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*");
        try {
            activity.startActivityForResult(intent, PICK);
        } catch (ActivityNotFoundException e) {
            picking = null;
            pick.no(text(R.string.file_no_picker));
        }
    }

    /**
     * The next file another app shared goes to the chat the page named: read from its address now, copied into the outbox,
     * asked about like a chosen file. The address is forgotten once it is taken. Called on the main thread.
     */
    void pickShared(ShareIn shares, boolean group, String id, Bridge.Pick pick) {
        if (picking != null || saving != null) {
            pick.no(text(R.string.file_busy));
            return;
        }
        String address = shares.nextFile();
        if (address == null) {
            pick.none(); // all of them went
            return;
        }
        picking = pick;
        this.group = group;
        this.chat = id;
        copyChosen(Uri.parse(address));
    }

    /** Called on the main thread. */
    void save(String id, Bridge.Pick pick) {
        if (busy()) {
            pick.no(text(R.string.file_busy));
            return;
        }
        picking = pick;
        try {
            work.execute(() -> {
                JSONObject where;
                try {
                    where = new JSONObject(core.call("file_path", new JSONObject().put("id", id).toString()));
                } catch (Exception e) {
                    activity.runOnUiThread(() -> end().no(text(R.string.file_gone)));
                    return;
                }
                activity.runOnUiThread(() -> keep(where));
            });
        } catch (RejectedExecutionException e) {
            end().no(text(R.string.file_busy));
        }
    }

    /**
     * The page wants to keep or share the log or the connection report ("logs" or "report"). The core puts the text in
     * a file of its own; the user chooses between a place for it (the system's dialog) and the system's sharing. The
     * page is told the name of the file when it is done. Called on the main thread.
     */
    void saveExport(String kind, Bridge.Pick pick) {
        if (busy()) {
            pick.no(text(R.string.file_busy));
            return;
        }
        picking = pick;
        try {
            work.execute(() -> {
                JSONObject where;
                try {
                    where = new JSONObject(core.call("export_path", new JSONObject().put("kind", kind).toString()));
                } catch (Exception e) {
                    activity.runOnUiThread(() -> end().no(text(R.string.export_failed)));
                    return;
                }
                activity.runOnUiThread(() -> offer(where));
            });
        } catch (RejectedExecutionException e) {
            end().no(text(R.string.file_busy));
        }
    }

    private static final java.util.regex.Pattern ACCOUNT_NAME =
            java.util.regex.Pattern.compile("echofog-account-[0-9-]{17}\\.fogacc");

    /**
     * A copy of the account kept where the user chooses: the core makes the file under the password (a JSON string
     * literal as the page wrote it), the system's dialog asks for the place, the bytes are written there and the file of
     * the app is deleted. Called on the main thread.
     */
    void saveAccount(String passwordLiteral, Bridge.Pick pick) {
        if (busy()) {
            pick.no(text(R.string.file_busy));
            return;
        }
        String password;
        try {
            password = new JSONArray("[" + passwordLiteral + "]").getString(0);
        } catch (Exception e) {
            pick.no(text(R.string.export_failed));
            return;
        }
        picking = pick;
        try {
            work.execute(() -> {
                JSONObject where;
                try {
                    where = new JSONObject(core.call("account_export", new JSONObject().put("password", password).toString()));
                } catch (Exception e) {
                    activity.runOnUiThread(() -> end().no(text(R.string.export_failed)));
                    return;
                }
                activity.runOnUiThread(() -> keepAccount(where));
            });
        } catch (RejectedExecutionException e) {
            end().no(text(R.string.file_busy));
        }
    }

    private void keepAccount(JSONObject where) {
        String path = where.optString("path");
        String name = where.optString("name");
        if (path.isEmpty() || !ACCOUNT_NAME.matcher(name).matches()) {
            end().no(text(R.string.export_failed));
            return;
        }
        saving = path;
        exportName = name;
        dropSaved = true;
        Intent intent = new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                .setType("application/octet-stream").putExtra(Intent.EXTRA_TITLE, name);
        try {
            activity.startActivityForResult(intent, SAVE);
        } catch (ActivityNotFoundException e) {
            end().no(text(R.string.file_no_picker));
        }
    }

    /**
     * A copy of an account chosen with the system's picker: copied into the outbox (no more than a copy may weigh) and
     * answered by its name there. Called on the main thread.
     */
    void pickAccount(Bridge.Pick pick) {
        if (busy()) {
            pick.no(text(R.string.file_busy));
            return;
        }
        picking = pick;
        Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*");
        try {
            activity.startActivityForResult(intent, PICK_ACCOUNT);
        } catch (ActivityNotFoundException e) {
            end().no(text(R.string.file_no_picker));
        }
    }

    private void copyAccount(Uri uri) {
        try {
            work.execute(() -> {
                File outbox = new File(CoreHost.dataDir(activity), "outbox");
                String rel;
                try (InputStream in = activity.getContentResolver().openInputStream(uri)) {
                    if (in == null) {
                        throw new IOException("no stream");
                    }
                    rel = OutboxCopy.copy(outbox, "account.fogacc", in, ACCOUNT_LIMIT);
                } catch (OutboxCopy.TooBig e) {
                    activity.runOnUiThread(() -> end().no(text(R.string.file_too_big)));
                    return;
                } catch (IOException | RuntimeException e) {
                    activity.runOnUiThread(() -> end().no(text(R.string.file_failed)));
                    return;
                }
                activity.runOnUiThread(() -> end().file(rel));
            });
        } catch (RejectedExecutionException e) {
            end().no(text(R.string.file_busy));
        }
    }

    private static final java.util.regex.Pattern EXPORT_NAME = java.util.regex.Pattern.compile("echofog-[a-z]{1,8}-[0-9-]{17}\\.txt");
    private static final int SHARE_MAX = 200 << 10; // what a share carries: the end of the text

    private void offer(JSONObject where) {
        String path = where.optString("path");
        String name = where.optString("name");
        if (path.isEmpty() || !EXPORT_NAME.matcher(name).matches()) {
            end().no(text(R.string.export_failed));
            return;
        }
        if (activity.isFinishing() || activity.isDestroyed()) {
            end().none();
            return;
        }
        boolean[] chose = new boolean[1];
        asked = new AlertDialog.Builder(activity).setTitle(text(R.string.export_title))
                .setItems(new CharSequence[] {text(R.string.export_save), text(R.string.export_share)}, (d, which) -> {
                    chose[0] = true;
                    if (which == 0) {
                        saving = path;
                        exportName = name;
                        Intent intent = new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                                .setType("text/plain").putExtra(Intent.EXTRA_TITLE, name);
                        try {
                            activity.startActivityForResult(intent, SAVE);
                        } catch (ActivityNotFoundException e) {
                            saving = null;
                            exportName = null;
                            end().no(text(R.string.file_no_picker));
                        }
                    } else {
                        share(path, name);
                    }
                })
                .setNegativeButton(R.string.confirm_no, null)
                .setOnDismissListener(d -> {
                    asked = null;
                    if (!chose[0]) {
                        end().none();
                    }
                }).create();
        asked.show();
    }

    /** The system's sharing of the text (the end of it, when it is long): another app gets it, the core does not send it. */
    private void share(String path, String name) {
        try {
            work.execute(() -> {
                String body;
                try (InputStream in = new FileInputStream(path)) {
                    java.io.ByteArrayOutputStream bytes = new java.io.ByteArrayOutputStream();
                    byte[] buffer = new byte[16 << 10];
                    for (int n; (n = in.read(buffer)) >= 0; ) {
                        bytes.write(buffer, 0, n);
                    }
                    byte[] all = bytes.toByteArray();
                    int from = Math.max(0, all.length - SHARE_MAX);
                    body = new String(all, from, all.length - from, java.nio.charset.StandardCharsets.UTF_8);
                } catch (IOException | RuntimeException e) {
                    activity.runOnUiThread(() -> end().no(text(R.string.export_failed)));
                    return;
                }
                activity.runOnUiThread(() -> {
                    Intent send = new Intent(Intent.ACTION_SEND).setType("text/plain")
                            .putExtra(Intent.EXTRA_SUBJECT, name).putExtra(Intent.EXTRA_TEXT, body);
                    try {
                        activity.startActivity(Intent.createChooser(send, text(R.string.export_share)));
                        end().file(name);
                    } catch (ActivityNotFoundException e) {
                        end().no(text(R.string.file_no_picker));
                    }
                });
            });
        } catch (RejectedExecutionException e) {
            end().no(text(R.string.file_busy));
        }
    }

    /** What the core said about the file: the dialog of the place is shown, after a warning for a kind that runs. */
    private void keep(JSONObject where) {
        String path = where.optString("path");
        String name = where.optString("name");
        if (path.isEmpty() || name.isEmpty()) {
            end().no(text(R.string.file_gone));
            return;
        }
        Runnable choose = () -> {
            saving = path;
            Intent intent = new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                    .setType("application/octet-stream").putExtra(Intent.EXTRA_TITLE, OutboxCopy.cleanName(name));
            try {
                activity.startActivityForResult(intent, SAVE);
            } catch (ActivityNotFoundException e) {
                saving = null;
                end().no(text(R.string.file_no_picker));
            }
        };
        if (where.optBoolean("risky")) {
            question(text(R.string.file_risky, name), choose, () -> end().none());
        } else {
            choose.run();
        }
    }

    private Bridge.Pick end() {
        if (dropSaved) {
            if (saving != null) {
                new File(saving).delete(); // the copy of an account stays nowhere but where the user put it
            }
            dropSaved = false;
        }
        Bridge.Pick pick = picking;
        picking = null;
        saving = null;
        savingText = null;
        exportName = null;
        return pick == null ? new Bridge.Pick() {
            @Override
            public void file(String rel) {}

            @Override
            public void none() {}

            @Override
            public void no(String text) {}
        } : pick;
    }

    /** The system's answer; true when it was one of ours. Called on the main thread. */
    boolean onResult(int request, int code, Intent data) {
        if (request == PICK_MANY) {
            Bridge.PickMany many = pickingMany;
            pickingMany = null;
            if (many == null) {
                return true;
            }
            List<Uri> uris = new ArrayList<>();
            if (code == Activity.RESULT_OK && data != null) {
                ClipData clip = data.getClipData();
                if (clip != null) {
                    for (int i = 0; i < clip.getItemCount(); i++) {
                        uris.add(clip.getItemAt(i).getUri());
                    }
                } else if (data.getData() != null) {
                    uris.add(data.getData());
                }
            }
            if (uris.isEmpty()) {
                many.none();
            } else if (uris.size() > MAX_ALBUM) {
                many.no(text(R.string.file_too_many));
            } else {
                copyMany(uris, many);
            }
            return true;
        }
        if (request == SAVE_TEXT) {
            String body = savingText;
            Uri uri = code == Activity.RESULT_OK && data != null ? data.getData() : null;
            if (uri == null || body == null) {
                end().none();
            } else {
                writeText(uri, body);
            }
            return true;
        }
        if (request == PICK_ACCOUNT) {
            Uri chosen = code == Activity.RESULT_OK && data != null ? data.getData() : null;
            if (chosen == null) {
                end().none();
            } else {
                copyAccount(chosen);
            }
            return true;
        }
        if (request != PICK && request != SAVE) {
            return false;
        }
        Uri uri = code == Activity.RESULT_OK && data != null ? data.getData() : null;
        if (uri == null) {
            end().none(); // the user did not choose: nothing happens
            return true;
        }
        if (request == PICK) {
            copyChosen(uri);
        } else {
            copyOut(uri);
        }
        return true;
    }

    private void copyChosen(Uri uri) {
        Bridge.Pick pick = picking;
        boolean toGroup = group;
        String to = chat;
        try {
            work.execute(() -> {
                File outbox = new File(CoreHost.dataDir(activity), "outbox");
                String name = null;
                long size = -1;
                try (Cursor c = activity.getContentResolver().query(uri, null, null, null, null)) {
                    if (c != null && c.moveToFirst()) {
                        int n = c.getColumnIndex(OpenableColumns.DISPLAY_NAME);
                        int s = c.getColumnIndex(OpenableColumns.SIZE);
                        name = n >= 0 ? c.getString(n) : null;
                        size = s >= 0 && !c.isNull(s) ? c.getLong(s) : -1;
                    }
                } catch (RuntimeException e) {
                    // a provider that does not tell: the copy has its own limit
                }
                if (size > OutboxCopy.LIMIT) {
                    activity.runOnUiThread(() -> end().no(text(R.string.file_too_big)));
                    return;
                }
                String rel;
                try (InputStream in = activity.getContentResolver().openInputStream(uri)) {
                    if (in == null) {
                        throw new IOException("no stream");
                    }
                    rel = OutboxCopy.copy(outbox, name, in, OutboxCopy.LIMIT);
                } catch (OutboxCopy.TooBig e) {
                    activity.runOnUiThread(() -> end().no(text(R.string.file_too_big)));
                    return;
                } catch (IOException | RuntimeException e) {
                    activity.runOnUiThread(() -> end().no(text(R.string.file_failed)));
                    return;
                }
                String label = chatName(toGroup, to);
                File copy = new File(new File(outbox, rel.substring(0, rel.indexOf('/'))), rel.substring(rel.indexOf('/') + 1));
                String shown = copy.getName() + " (" + size(copy.length()) + ")";
                activity.runOnUiThread(() -> question(text(R.string.file_send_ask, shown, label), () -> {
                    end(); // the pick is answered below
                    pick.file(rel);
                }, () -> {
                    OutboxCopy.discard(outbox, rel);
                    end().none();
                }));
            });
        } catch (RejectedExecutionException e) {
            end().no(text(R.string.file_busy));
        }
    }

    /** One copy each; on the first failure the copies already made go. Not on the main thread. */
    private void copyMany(List<Uri> uris, Bridge.PickMany many) {
        try {
            work.execute(() -> {
                File outbox = new File(CoreHost.dataDir(activity), "outbox");
                List<String> rels = new ArrayList<>();
                List<Long> sizes = new ArrayList<>();
                String failed = null;
                for (Uri uri : uris) {
                    String name = null;
                    long size = -1;
                    try (Cursor c = activity.getContentResolver().query(uri, null, null, null, null)) {
                        if (c != null && c.moveToFirst()) {
                            int n = c.getColumnIndex(OpenableColumns.DISPLAY_NAME);
                            int s = c.getColumnIndex(OpenableColumns.SIZE);
                            name = n >= 0 ? c.getString(n) : null;
                            size = s >= 0 && !c.isNull(s) ? c.getLong(s) : -1;
                        }
                    } catch (RuntimeException e) {
                        // a provider that does not tell: the copy has its own limit
                    }
                    if (size > OutboxCopy.LIMIT) {
                        failed = text(R.string.file_too_big);
                        break;
                    }
                    try (InputStream in = activity.getContentResolver().openInputStream(uri)) {
                        if (in == null) {
                            throw new IOException("no stream");
                        }
                        String rel = OutboxCopy.copy(outbox, name, in, OutboxCopy.LIMIT);
                        rels.add(rel);
                        sizes.add(new File(new File(outbox, rel.substring(0, rel.indexOf('/'))), rel.substring(rel.indexOf('/') + 1)).length());
                    } catch (OutboxCopy.TooBig e) {
                        failed = text(R.string.file_too_big);
                        break;
                    } catch (IOException | RuntimeException e) {
                        failed = text(R.string.file_failed);
                        break;
                    }
                }
                String why = failed;
                if (why != null) {
                    for (String rel : rels) {
                        OutboxCopy.discard(outbox, rel);
                    }
                }
                activity.runOnUiThread(() -> {
                    if (why != null) {
                        many.no(why);
                    } else {
                        many.files(rels, sizes);
                    }
                });
            });
        } catch (RejectedExecutionException e) {
            many.no(text(R.string.file_busy));
        }
    }

    private void writeText(Uri uri, String body) {
        try {
            work.execute(() -> {
                try (OutputStream out = activity.getContentResolver().openOutputStream(uri, "w")) {
                    if (out == null) {
                        throw new IOException("no stream");
                    }
                    out.write(body.getBytes(java.nio.charset.StandardCharsets.UTF_8));
                } catch (IOException | RuntimeException e) {
                    activity.runOnUiThread(() -> end().no(text(R.string.file_failed)));
                    return;
                }
                activity.runOnUiThread(() -> end().file("message.txt"));
            });
        } catch (RejectedExecutionException e) {
            end().no(text(R.string.file_busy));
        }
    }

    private void copyOut(Uri uri) {
        String path = saving;
        String made = exportName;
        try {
            work.execute(() -> {
                try (InputStream in = new FileInputStream(path);
                        OutputStream out = activity.getContentResolver().openOutputStream(uri, "w")) {
                    if (out == null) {
                        throw new IOException("no stream");
                    }
                    byte[] buffer = new byte[64 << 10];
                    for (int n; (n = in.read(buffer)) >= 0; ) {
                        out.write(buffer, 0, n);
                    }
                } catch (IOException | RuntimeException e) {
                    activity.runOnUiThread(() -> end().no(text(R.string.file_failed)));
                    return;
                }
                activity.runOnUiThread(() -> {
                    Bridge.Pick done = end();
                    if (made != null) {
                        done.file(made); // the page is told which file was kept
                    } else {
                        done.none();
                    }
                });
            });
        } catch (RejectedExecutionException e) {
            end().no(text(R.string.file_busy));
        }
    }

    /** The name of the chat as the core lists it, or a plain word for one that is not found. Not on the main thread. */
    private String chatName(boolean toGroup, String id) {
        try {
            JSONArray rows = new JSONArray(core.call("ChatList", "[]"));
            for (int i = 0; i < rows.length(); i++) {
                JSONObject row = rows.getJSONObject(i);
                JSONObject ref = row.optJSONObject("ref");
                if (ref != null && id.equals(ref.optString("id")) && !row.optString("title").isEmpty()) {
                    return row.getString("title");
                }
            }
        } catch (Exception e) {
            // the name only makes the question plainer
        }
        return text(toGroup ? R.string.file_this_space : R.string.file_this_chat);
    }

    private static String size(long bytes) {
        if (bytes < 1 << 10) {
            return bytes + " B";
        }
        double v = bytes;
        String[] units = {"KiB", "MiB", "GiB"};
        int u = -1;
        while (v >= 1024 && u < units.length - 1) {
            v /= 1024;
            u++;
        }
        return String.format(Locale.ROOT, "%.1f %s", v, units[u]);
    }

    /** One question at a time, in the host's own dialog; a dismissed dialog is a no. */
    private void question(String message, Runnable yes, Runnable no) {
        if (activity.isFinishing() || activity.isDestroyed()) {
            no.run();
            return;
        }
        boolean[] answered = new boolean[1];
        asked = new AlertDialog.Builder(activity).setMessage(message)
                .setPositiveButton(R.string.confirm_yes, (d, w) -> {
                    answered[0] = true;
                    yes.run();
                })
                .setNegativeButton(R.string.confirm_no, null)
                .setOnDismissListener(d -> {
                    asked = null;
                    if (!answered[0]) {
                        no.run();
                    }
                }).create();
        asked.show();
        // a window drawn over the dialog must not get the user's yes
        asked.getButton(AlertDialog.BUTTON_POSITIVE).setFilterTouchesWhenObscured(true);
    }

    /** The window goes away: what waits is answered with nothing. */
    void close() {
        if (asked != null) {
            asked.dismiss();
        }
        if (picking != null) {
            end().none();
        }
        if (pickingMany != null) {
            Bridge.PickMany many = pickingMany;
            pickingMany = null;
            many.none();
        }
    }
}
