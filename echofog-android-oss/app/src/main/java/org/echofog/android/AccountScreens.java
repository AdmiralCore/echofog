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
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import java.io.File;
import java.security.SecureRandom;
import java.util.concurrent.CompletableFuture;
import mobile.Callbacks;
import mobile.Mobile;

/**
 * The screens of a first run that handle the recovery phrase: a new account shows its phrase and asks
 * for some of its words before it is made, a restore takes a typed one. They are native on purpose. A phrase never passes the web page, which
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
    private Runnable previous; // the step the system's back returns to; null: the first screen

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
        if (previous != null) {
            previous.run();
            return true;
        }
        welcome();
        return true;
    }

    /** The activity goes away. */
    void close() {
        closed = true;
        if (poll != null) {
            handler.removeCallbacks(poll);
        }
        previous = null;
        column.removeAllViews();
    }

    private void clear(boolean secret) {
        previous = null;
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
        button(R.string.account_link).setOnClickListener(v -> link());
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
            text(activity.getString(R.string.account_failed, reason(e)), 15);
            return;
        }
        showPhrase(phrase);
    }

    private void showPhrase(String phrase) {
        if (leaveIfMade()) {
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
        saved.setOnCheckedChangeListener((box, on) -> go.setEnabled(on));
        go.setOnClickListener(v -> askWords(phrase));
        button(R.string.back).setOnClickListener(v -> back());
    }

    /** The account is made only once the asked words of the phrase are typed in. */
    private void askWords(String phrase) {
        if (leaveIfMade()) {
            return;
        }
        PhraseQuiz quiz = new PhraseQuiz(phrase.split(" "), new SecureRandom());
        clear(true);
        previous = () -> showPhrase(phrase);
        title(R.string.quiz_title);
        text(activity.getString(R.string.quiz_hint), 15);
        int[] asked = quiz.positions();
        EditText[] fields = new EditText[asked.length];
        for (int i = 0; i < asked.length; i++) {
            text(activity.getString(R.string.quiz_word, asked[i] + 1), 15);
            fields[i] = new PhraseField(activity);
            fields[i].setSingleLine(true);
            guard(fields[i], 0);
            column.addView(fields[i], wide());
        }
        TextView status = text("", 15);
        Button go = button(R.string.quiz_make);
        go.setEnabled(false);
        TextWatcher check = changed(() -> {
            String[] typed = new String[fields.length];
            boolean filled = true;
            for (int i = 0; i < fields.length; i++) {
                typed[i] = fields[i].getText().toString();
                filled &= !typed[i].trim().isEmpty();
            }
            boolean right = quiz.passes(typed);
            status.setText(filled && !right ? activity.getString(R.string.quiz_wrong) : "");
            go.setEnabled(!busy && right);
        });
        for (EditText field : fields) {
            field.addTextChangedListener(check);
        }
        go.setOnClickListener(v -> seal(phrase, false, go, status));
        button(R.string.quiz_again).setOnClickListener(v -> {
            if (!busy) {
                showPhrase(phrase);
            }
        });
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
        guard(typed, InputType.TYPE_TEXT_FLAG_MULTI_LINE);
        column.addView(typed, wide());
        TextView status = text("", 15);
        Button go = button(R.string.restore_button);
        go.setEnabled(false);
        typed.addTextChangedListener(changed(() -> {
            String now = typed.getText().toString();
            PhraseProblem problem = PhraseProblem.of(Mobile.checkPhrase(now));
            status.setText(now.trim().isEmpty() ? "" : describe(problem));
            go.setEnabled(!busy && problem.kind == PhraseProblem.Kind.NONE);
        }));
        go.setOnClickListener(v -> seal(typed.getText().toString(), true, go, status));
        button(R.string.back).setOnClickListener(v -> back());
    }


    // ---- Sign in from another device (MULTIDEVICE-2B-5) -------------------------------------------------------------
    // The phone has no account yet: the core runs a guest for the linking only. The invitation is shown as text to copy or share
    // (the main device pastes it), then the six digits; the root never reaches this code: the core makes the profile itself.

    private final Handler handler = new Handler(Looper.getMainLooper());
    private volatile boolean linking;
    private volatile boolean matched;
    private volatile String invitation = "";
    private volatile String code = "";
    private volatile String received = "";
    private volatile String linkError = "";
    private volatile long linkStarted;
    /** What the person pasted as entry nodes; kept for a retry. */
    private String entryText = "";
    /** The country on the screen, suggested by the system until the person changes it. */
    private String countryText;
    private Runnable poll;

    private File guestDir() {
        return new File(activity.getCacheDir(), "linkguest");
    }

    /** The guest has no window of its own: its events and sockets need nothing from the host. */
    private static final class GuestCallbacks implements Callbacks {
        @Override
        public void protect(long fd) {}

        @Override
        public String localAddrs() {
            return "";
        }

        // a guest that is only being linked looks for nobody nearby
        @Override
        public String nearbyNetwork() {
            return "";
        }

        @Override
        public void bindNearby(long fd) {}

        @Override
        public void nearbyListening(boolean open) {}

        @Override
        public void onEvent(String json) {}
    }

    private void link() {
        if (leaveIfMade()) {
            return;
        }
        clear(false);
        onWelcome = false;
        title(R.string.link_title);
        text(activity.getString(R.string.link_hint), 15);
        text(activity.getString(R.string.link_warn), 15).setTypeface(Typeface.DEFAULT_BOLD);
        text(activity.getString(R.string.link_country), 15);
        EditText country = new EditText(activity);
        guard(country, InputType.TYPE_TEXT_FLAG_CAP_CHARACTERS);
        country.setSingleLine(true);
        country.setText(countryText != null ? countryText : java.util.Locale.getDefault().getCountry());
        column.addView(country, wide());
        text(activity.getString(R.string.link_entry), 15);
        EditText entry = new EditText(activity);
        guard(entry, InputType.TYPE_TEXT_FLAG_MULTI_LINE);
        entry.setMaxLines(4);
        entry.setText(entryText);
        column.addView(entry, wide());
        text(activity.getString(R.string.link_entry_hint), 13);
        Button go = button(R.string.link_start);
        go.setOnClickListener(v -> {
            entryText = entry.getText().toString();
            countryText = country.getText().toString();
            startLink(go);
        });
        button(R.string.back).setOnClickListener(v -> back());
    }

    private void startLink(Button go) {
        go.setEnabled(false);
        invitation = code = received = linkError = "";
        matched = false;
        linking = true;
        previous = this::cancelLink;
        showLink();
        java.util.List<String> entries = LinkSteps.entryLines(entryText);
        String country = LinkSteps.countryCode(countryText);
        new Thread(() -> {
            try {
                Mobile.linkGuestStart(guestDir().getAbsolutePath(), new GuestCallbacks());
                if (!country.isEmpty()) {
                    Mobile.linkGuestSetCountry(country);
                }
                for (String line : entries) {
                    Mobile.linkGuestAddEntry(line);
                }
                linkStarted = SystemClock.elapsedRealtime();
            } catch (Exception e) {
                Mobile.linkGuestCancel(guestDir().getAbsolutePath());
                linkError = reason(e);
                activity.runOnUiThread(() -> { linking = false; showLink(); });
                return;
            }
            schedulePoll();
        }, "echofog-link").start();
    }

    private void schedulePoll() {
        poll = () -> new Thread(this::pollLink, "echofog-link-poll").start();
        handler.postDelayed(poll, LinkSteps.POLL_MS);
    }

    /** One look at the core, off the main thread. */
    private void pollLink() {
        if (closed || !linking) {
            return;
        }
        try {
            if (invitation.isEmpty()) {
                invitation = Mobile.linkGuestInvitation();
                if (LinkSteps.startTimedOut(invitation, linkStarted, SystemClock.elapsedRealtime())) {
                    throw new IllegalStateException(activity.getString(R.string.link_no_server));
                }
            } else if (code.isEmpty()) {
                code = Mobile.linkGuestCode();
            } else if (matched) {
                received = Mobile.linkGuestReceive(CoreHost.dataDir(activity), guestDir().getAbsolutePath(), new KeystoreSecretStore());
            }
        } catch (Exception e) {
            linkError = reason(e);
            linking = false;
            Mobile.linkGuestCancel(guestDir().getAbsolutePath());
        }
        activity.runOnUiThread(() -> {
            if (closed) {
                return;
            }
            showLink();
            if (linking && received.isEmpty()) {
                schedulePoll();
            }
        });
    }

    private void showLink() {
        clear(false);
        onWelcome = false;
        title(R.string.link_title);
        if (!linkError.isEmpty()) {
            text(activity.getString(R.string.link_failed, linkError), 15);
            button(R.string.link_retry).setOnClickListener(v -> link());
            button(R.string.back).setOnClickListener(v -> back());
            previous = this::welcome;
            return;
        }
        previous = this::cancelLink;
        switch (LinkSteps.of(invitation, code, matched, received)) {
            case STARTING:
                text(activity.getString(R.string.link_starting), 15);
                break;
            case INVITATION:
                text(activity.getString(R.string.link_show), 15);
                TextView shown = text(invitation, 12);
                shown.setTypeface(Typeface.MONOSPACE);
                shown.setTextIsSelectable(true);
                button(R.string.link_copy).setOnClickListener(v -> copyInvitation());
                button(R.string.link_share).setOnClickListener(v -> shareInvitation());
                text(activity.getString(R.string.link_waiting), 15);
                break;
            case CODE:
                text(activity.getString(R.string.link_compare), 16);
                text(LinkSteps.digits(code), 36).setTypeface(Typeface.MONOSPACE);
                button(R.string.link_match).setOnClickListener(v -> decide(true));
                button(R.string.link_nomatch).setOnClickListener(v -> decide(false));
                break;
            case CONFIRMED:
                text(LinkSteps.digits(code), 36).setTypeface(Typeface.MONOSPACE);
                text(activity.getString(R.string.link_after_match), 15);
                break;
            default:
                linking = false;
                text(activity.getString(R.string.link_done), 16);
                if (LinkSteps.withoutCopy(received)) {
                    text(activity.getString(R.string.link_no_copy), 15);
                }
                text(activity.getString(R.string.link_no_phrase), 15);
                button(R.string.account_continue).setOnClickListener(v -> leaveIfMade());
                previous = null;
                return;
        }
        button(R.string.link_cancel).setOnClickListener(v -> cancelLink());
    }

    private void decide(boolean yes) {
        new Thread(() -> {
            try {
                Mobile.linkGuestMatched(yes);
            } catch (Exception e) {
                linkError = reason(e);
            }
            activity.runOnUiThread(() -> {
                if (yes && linkError.isEmpty()) {
                    matched = true;
                    showLink();
                } else if (!yes) {
                    cancelLink();
                } else {
                    linking = false;
                    showLink();
                }
            });
        }, "echofog-link-answer").start();
    }

    private void copyInvitation() {
        ClipboardManager clips = (ClipboardManager) activity.getSystemService(Context.CLIPBOARD_SERVICE);
        if (clips != null) {
            clips.setPrimaryClip(ClipData.newPlainText("EchoFog", invitation));
        }
    }

    private void shareInvitation() {
        Intent send = new Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, invitation);
        activity.startActivity(Intent.createChooser(send, activity.getString(R.string.link_share)));
    }

    private void cancelLink() {
        linking = false;
        matched = false;
        invitation = code = received = "";
        if (poll != null) {
            handler.removeCallbacks(poll);
        }
        new Thread(() -> Mobile.linkGuestCancel(guestDir().getAbsolutePath()), "echofog-link-cancel").start();
        welcome();
    }

    /** A field for words of a phrase: the keyboard learns and suggests nothing, nothing else keeps them. */
    private static void guard(EditText field, int flags) {
        field.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD
                | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS | flags);
        // no full-screen editor: it is the keyboard's own window, which is not secure like this one
        field.setImeOptions(EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING
                | EditorInfo.IME_FLAG_NO_EXTRACT_UI | EditorInfo.IME_FLAG_NO_FULLSCREEN);
        field.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
        field.setSaveEnabled(false);
        sensitive(field);
    }

    private static TextWatcher changed(Runnable then) {
        return new TextWatcher() {
            @Override
            public void beforeTextChanged(CharSequence s, int start, int count, int after) {}

            @Override
            public void onTextChanged(CharSequence s, int start, int before, int count) {}

            @Override
            public void afterTextChanged(Editable s) {
                then.run();
            }
        };
    }

    private String reason(Exception e) {
        return CoreText.shown(e.getMessage(), "ru".equals(activity.getString(R.string.language)),
                activity.getString(R.string.core_refused));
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

    /**
     * Seals the phrase as the account, off the main thread: the keystore may take its time. A typed phrase is of an
     * account that already lives: its profile signs no device list of its own (it may take the account over).
     */
    private void seal(String phrase, boolean typed, Button go, TextView status) {
        if (busy || leaveIfMade()) {
            return;
        }
        go.setEnabled(false);
        status.setText(R.string.account_making);
        String dir = CoreHost.dataDir(activity);
        attach(SEALING.start(command -> new Thread(command, "echofog-account").start(), () -> {
            try {
                if (typed) {
                    Mobile.restoreAccount(dir, phrase, new KeystoreSecretStore());
                } else {
                    Mobile.createAccount(dir, phrase, new KeystoreSecretStore());
                }
                return null;
            } catch (Exception e) {
                return reason(e); // the binding's errors hold no phrase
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
