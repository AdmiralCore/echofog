package org.echofog.android;

import android.app.Activity;
import android.graphics.Typeface;
import android.os.Build;
import android.text.Editable;
import android.text.InputType;
import android.text.TextWatcher;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowManager;
import android.view.inputmethod.EditorInfo;
import android.widget.Button;
import android.widget.CheckBox;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TableLayout;
import android.widget.TableRow;
import android.widget.TextView;
import java.util.concurrent.CompletableFuture;
import mobile.Mobile;

/**
 * The screens of a first run that handle the recovery phrase: a new account shows its phrase once,
 * a restore takes a typed one. They are native on purpose. A phrase never passes the web page, which
 * shows other people's text, nor the bridge (platforms.md §1.3). While a phrase can be on the screen
 * the window is secure: no screenshot, no recording, no picture among the recent apps.
 *
 * <p>Nothing here is saved with the activity's state or written to the log. An account is made only
 * by the last button, so a screen that is lost before it leaves nothing behind.
 */
final class AccountScreens {
    // of the process, not of one window: a window made again joins what goes on
    private static final Sealing SEALING = new Sealing();

    private final Activity activity;
    private final ViewGroup root;
    private final Runnable made;
    private final ScrollView screen;
    private final LinearLayout column;
    private boolean onWelcome;
    private boolean busy; // the account is being sealed
    private boolean closed;
    private boolean left;

    AccountScreens(Activity activity, ViewGroup root, Runnable made) {
        this.activity = activity;
        this.root = root;
        this.made = made;
        screen = new ScrollView(activity);
        screen.setFillViewport(true);
        screen.setSaveFromParentEnabled(false);
        // a window drawn over these screens must not get the user's touches
        screen.setFilterTouchesWhenObscured(true);
        column = new LinearLayout(activity);
        column.setOrientation(LinearLayout.VERTICAL);
        column.setPadding(dp(24), dp(32), dp(24), dp(32));
        screen.addView(column, new ScrollView.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        root.addView(screen);
        CompletableFuture<String> going = SEALING.running();
        if (going == null) {
            welcome();
        } else {
            clear(false);
            title(R.string.account_making);
            onWelcome = false;
            attach(going, null, null);
        }
    }

    /** Leaves these screens if there is an account by now. */
    boolean leaveIfMade() {
        if (left) {
            return true;
        }
        if (busy || !CoreHost.accountExists(activity)) {
            return false;
        }
        leave();
        return true;
    }

    private void leave() {
        if (left) {
            return;
        }
        left = true;
        clear(false);
        root.removeView(screen);
        made.run();
    }

    /** The system's back: from a step to the first screen. False when there is nothing to go back to. */
    boolean back() {
        if (busy) {
            return true; // what is being made is not left half way
        }
        if (onWelcome) {
            return false;
        }
        welcome();
        return true;
    }

    /** The activity goes away. */
    void close() {
        closed = true;
        column.removeAllViews();
    }

    private void clear(boolean secret) {
        column.removeAllViews();
        screen.scrollTo(0, 0);
        onWelcome = !secret;
        if (secret) {
            activity.getWindow().addFlags(WindowManager.LayoutParams.FLAG_SECURE);
        } else {
            activity.getWindow().clearFlags(WindowManager.LayoutParams.FLAG_SECURE);
        }
    }

    private void welcome() {
        clear(false);
        text("EchoFog", 28).setTypeface(Typeface.DEFAULT_BOLD);
        text(activity.getString(R.string.account_tagline), 16);
        button(R.string.account_new).setOnClickListener(v -> create());
        button(R.string.account_restore).setOnClickListener(v -> restore());
    }

    private void create() {
        if (leaveIfMade()) {
            return;
        }
        final String phrase;
        try {
            phrase = Mobile.newMnemonic();
        } catch (Exception e) {
            welcome();
            text(activity.getString(R.string.account_failed, e.getMessage()), 15);
            return;
        }
        clear(true);
        title(R.string.phrase_title);
        text(activity.getString(R.string.phrase_hint), 15);
        column.addView(words(phrase.split(" ")), wide());
        CheckBox saved = new CheckBox(activity);
        saved.setText(R.string.phrase_saved);
        saved.setSaveEnabled(false);
        column.addView(saved, wide());
        Button go = button(R.string.account_continue);
        go.setEnabled(false);
        saved.setOnCheckedChangeListener((box, on) -> go.setEnabled(on && !busy));
        TextView status = text("", 15);
        go.setOnClickListener(v -> seal(phrase, go, status));
        button(R.string.back).setOnClickListener(v -> back());
    }

    private void restore() {
        if (leaveIfMade()) {
            return;
        }
        clear(true);
        title(R.string.restore_title);
        text(activity.getString(R.string.restore_hint), 15);
        text(activity.getString(R.string.restore_note), 15);
        EditText typed = new PhraseField(activity);
        typed.setHint(R.string.restore_field);
        typed.setMinLines(3);
        typed.setGravity(Gravity.TOP | Gravity.START);
        // the keyboard must learn and suggest nothing, and nothing else keep what is typed
        typed.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD
                | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS | InputType.TYPE_TEXT_FLAG_MULTI_LINE);
        // no full-screen editor: it is the keyboard's own window, which is not secure like this one
        typed.setImeOptions(EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING
                | EditorInfo.IME_FLAG_NO_EXTRACT_UI | EditorInfo.IME_FLAG_NO_FULLSCREEN);
        typed.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
        typed.setSaveEnabled(false);
        sensitive(typed);
        column.addView(typed, wide());
        TextView status = text("", 15);
        Button go = button(R.string.restore_button);
        go.setEnabled(false);
        typed.addTextChangedListener(new TextWatcher() {
            @Override
            public void beforeTextChanged(CharSequence s, int start, int count, int after) {}

            @Override
            public void onTextChanged(CharSequence s, int start, int before, int count) {}

            @Override
            public void afterTextChanged(Editable s) {
                PhraseProblem problem = PhraseProblem.of(Mobile.checkPhrase(s.toString()));
                status.setText(s.toString().trim().isEmpty() ? "" : describe(problem));
                go.setEnabled(!busy && problem.kind == PhraseProblem.Kind.NONE);
            }
        });
        go.setOnClickListener(v -> seal(typed.getText().toString(), go, status));
        button(R.string.back).setOnClickListener(v -> back());
    }

    private String describe(PhraseProblem problem) {
        switch (problem.kind) {
            case NONE:
                return activity.getString(R.string.phrase_valid);
            case COUNT:
                return activity.getString(R.string.words_count, problem.number);
            case WORD:
                return activity.getString(R.string.word_unknown, problem.number);
            case CHECKSUM:
                return activity.getString(R.string.phrase_checksum);
            default:
                return activity.getString(R.string.phrase_other);
        }
    }

    /** Seals the phrase as the account, off the main thread: the keystore may take its time. */
    private void seal(String phrase, Button go, TextView status) {
        if (busy || leaveIfMade()) {
            return;
        }
        go.setEnabled(false);
        status.setText(R.string.account_making);
        String dir = CoreHost.dataDir(activity);
        attach(SEALING.start(command -> new Thread(command, "echofog-account").start(), () -> {
            try {
                Mobile.createAccount(dir, phrase, new KeystoreSecretStore());
                return null;
            } catch (Exception e) {
                return String.valueOf(e.getMessage()); // the binding's errors hold no phrase
            }
        }), go, status);
    }

    /** Waits for a sealing; go and status are of the screen that asked, or null. */
    private void attach(CompletableFuture<String> sealing, Button go, TextView status) {
        busy = true;
        sealing.thenAccept(error -> activity.runOnUiThread(() -> {
            busy = false;
            if (closed || leaveIfMade()) {
                return; // a window made again attaches to the sealing or finds the account
            }
            String text = activity.getString(R.string.account_failed, error);
            if (status == null) {
                welcome();
                text(text, 15);
            } else {
                status.setText(text);
                go.setEnabled(true);
            }
        }));
    }

    /** The words, numbered, in two columns. */
    private TableLayout words(String[] words) {
        TableLayout table = new TableLayout(activity);
        table.setStretchAllColumns(true);
        int rows = (words.length + 1) / 2;
        for (int r = 0; r < rows; r++) {
            TableRow row = new TableRow(activity);
            for (int i : new int[] {r, r + rows}) {
                TextView cell = new TextView(activity);
                if (i < words.length) {
                    cell.setText((i + 1) + ". " + words[i]);
                }
                cell.setTextSize(TypedValue.COMPLEX_UNIT_SP, 17);
                cell.setTypeface(Typeface.MONOSPACE);
                cell.setPadding(0, dp(6), dp(8), dp(6));
                row.addView(cell);
            }
            table.addView(row);
        }
        sensitive(table);
        return table;
    }

    /** From Android 14: only accessibility tools read it, not every service that asked for the screen. */
    private static void sensitive(View view) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            view.setAccessibilityDataSensitive(View.ACCESSIBILITY_DATA_SENSITIVE_YES);
        }
    }

    private void title(int id) {
        text(activity.getString(id), 22).setTypeface(Typeface.DEFAULT_BOLD);
    }

    private TextView text(String value, int sp) {
        TextView t = new TextView(activity);
        t.setText(value);
        t.setTextSize(TypedValue.COMPLEX_UNIT_SP, sp);
        t.setPadding(0, 0, 0, dp(12));
        column.addView(t, wide());
        return t;
    }

    private Button button(int label) {
        Button b = new Button(activity);
        b.setText(label);
        column.addView(b, wide());
        return b;
    }

    private static LinearLayout.LayoutParams wide() {
        return new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
    }

    private int dp(int value) {
        return Math.round(value * activity.getResources().getDisplayMetrics().density);
    }
}
