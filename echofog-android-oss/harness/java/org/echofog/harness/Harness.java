package org.echofog.harness;

import android.app.Instrumentation;
import android.content.Context;
import android.net.Credentials;
import android.net.LocalServerSocket;
import android.net.LocalSocket;
import android.os.Bundle;
import android.util.Log;
import java.io.BufferedReader;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.lang.reflect.Constructor;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.nio.charset.StandardCharsets;
import org.json.JSONObject;

/**
 * Test tooling, not a part of the app: it gives the core of the running debug build the named commands
 * of the binding, which the screens cannot reach yet. It is instrumentation, so the system runs it
 * only over a package signed with the same key, and only when adb asks. It listens on a local socket
 * and answers the shell and root alone. It writes no command, argument or answer to the log.
 */
public final class Harness extends Instrumentation {
    private static final String TAG = "EchoFogHarness";
    private static final String SOCKET = "echofog.harness";
    private static final String IDENTITY_ENTROPY = "echofog/mobile/identity/v1";

    @Override
    public void onCreate(Bundle arguments) {
        super.onCreate(arguments);
        start();
    }

    @Override
    public void onStart() {
        try (LocalServerSocket server = new LocalServerSocket(SOCKET)) {
            Log.i(TAG, "ready");
            while (true) {
                try (LocalSocket client = server.accept()) {
                    Credentials who = client.getPeerCredentials();
                    if (who.getUid() != 2000 && who.getUid() != 0) {
                        continue;
                    }
                    if (!serve(client)) {
                        break;
                    }
                } catch (IOException e) {
                    Log.w(TAG, "a connection failed");
                }
            }
        } catch (IOException e) {
            Log.e(TAG, "no socket: " + e.getMessage());
        }
        finish(0, new Bundle());
    }

    /** One request line, one answer line. False ends the harness. */
    private boolean serve(LocalSocket client) throws IOException {
        BufferedReader in = new BufferedReader(new InputStreamReader(client.getInputStream(), StandardCharsets.UTF_8));
        OutputStream out = client.getOutputStream();
        String line = in.readLine();
        JSONObject answer = new JSONObject();
        boolean more = true;
        try {
            JSONObject ask = new JSONObject(line == null ? "{}" : line);
            switch (ask.optString("op")) {
                case "call":
                    answer.put("out", call(ask.getString("cmd"), ask.optString("args", "{}")));
                    break;
                case "dial": // a session with the node of a card, as a test's other side gives it
                    answer.put("out", (String) app().loadClass("mobile.Mobile").getMethod("dial", String.class)
                            .invoke(null, new JSONObject().put("envelope", ask.getString("card")).toString()));
                    break;
                case "seal":
                    seal(ask.getString("phrase"));
                    break;
                case "quit":
                    more = false;
                    break;
                default:
                    throw new IllegalArgumentException("unknown op");
            }
            answer.put("ok", true);
        } catch (InvocationTargetException e) {
            refuse(answer, e.getCause());
        } catch (Exception e) {
            refuse(answer, e);
        }
        out.write((answer.toString() + "\n").getBytes(StandardCharsets.UTF_8));
        out.flush();
        return more;
    }

    private static void refuse(JSONObject answer, Throwable why) {
        try {
            answer.put("ok", false).put("err", String.valueOf(why == null ? null : why.getMessage()));
        } catch (org.json.JSONException ignored) {
            // a string and a boolean always fit
        }
    }

    private ClassLoader app() {
        return getTargetContext().getClassLoader();
    }

    private String call(String command, String args) throws Exception {
        Method m = app().loadClass("mobile.Mobile").getMethod("call", String.class, String.class);
        return (String) m.invoke(null, command, args);
    }

    /**
     * What a clean install restored by its phrase holds: the phrase sealed by the app's own keystore
     * key, where the core looks for it. It refuses to replace an account.
     */
    private void seal(String phrase) throws Exception {
        Context context = getTargetContext();
        File dir = new File(context.getFilesDir(), "core");
        File account = new File(dir, "identity.sealed");
        if (account.exists()) {
            throw new IllegalStateException("there is an account already");
        }
        Constructor<?> make = app().loadClass("org.echofog.android.KeystoreSecretStore").getDeclaredConstructor();
        make.setAccessible(true);
        Object keystore = make.newInstance();
        Method wrap = keystore.getClass().getDeclaredMethod("wrap", byte[].class, byte[].class);
        wrap.setAccessible(true);
        byte[] blob = (byte[]) wrap.invoke(keystore, phrase.getBytes(StandardCharsets.UTF_8),
                IDENTITY_ENTROPY.getBytes(StandardCharsets.UTF_8));
        if (!dir.isDirectory() && !dir.mkdirs()) {
            throw new IOException("no data directory");
        }
        try (FileOutputStream file = new FileOutputStream(account)) {
            file.write(blob);
        }
    }
}
