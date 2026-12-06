package org.echofog.android;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.database.Cursor;
import android.net.Uri;
import android.provider.OpenableColumns;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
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

    private final Activity activity;
    private final Executor work;
    private final Bridge.Core core;
    private Bridge.Pick picking; // the pick that waits for the system's picker, or for the copy
    private boolean group;
    private String chat;
    private String saving; // the file to keep, while the system's dialog for the place is shown
    private AlertDialog asked;

    FileHost(Activity activity, Executor work, Bridge.Core core) {
        this.activity = activity;
        this.work = work;
        this.core = core;
    }

    private String text(int id, Object... args) {
        return activity.getString(id, args);
    }

    /** Called on the main thread. */
    void pick(boolean group, String id, Bridge.Pick pick) {
        if (picking != null || saving != null) {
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

    /** Called on the main thread. */
    void save(String id, Bridge.Pick pick) {
        if (picking != null || saving != null) {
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
        Bridge.Pick pick = picking;
        picking = null;
        saving = null;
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

    private void copyOut(Uri uri) {
        String path = saving;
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
                activity.runOnUiThread(() -> end().none());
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
    }
}
