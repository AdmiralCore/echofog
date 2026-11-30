package org.echofog.android;

import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.Executor;
import java.util.concurrent.RejectedExecutionException;
import java.util.concurrent.TimeUnit;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;

/**
 * JVM tests of the parts of the host that need no Android: the bridge, the asset paths and the
 * sealed blob. A plain main, so they run with the JDK alone: see test.sh.
 */
public final class HostTests {
    private static int failures;
    private static String current;

    private static void check(boolean ok, String what) {
        if (!ok) {
            failures++;
            System.out.println("FAIL " + current + ": " + what);
        }
    }

    private static void same(Object got, Object want, String what) {
        check(want == null ? got == null : want.equals(got), what + ": got " + got + ", want " + want);
    }

    interface Body {
        void run() throws Exception;
    }

    private static void test(String name, Body body) {
        current = name;
        try {
            body.run();
        } catch (Throwable t) {
            failures++;
            System.out.println("FAIL " + name + ": " + t);
        }
    }

    // a core that records its calls
    private static final class FakeCore implements Bridge.Core {
        final List<String> calls = new ArrayList<>();
        Exception fail;
        RuntimeException crash;

        @Override
        public String call(String method, String args) throws Exception {
            calls.add(method + " " + args);
            if (crash != null) {
                throw crash;
            }
            if (fail != null) {
                throw fail;
            }
            return "\"done\"";
        }
    }

    private static final class Out implements Bridge.Page {
        final List<String> sent = new ArrayList<>();

        @Override
        public void post(String message) {
            sent.add(message);
        }
    }

    private static final Executor NOW = Runnable::run;

    private static void bridgeTests() {
        test("a call reaches the core and its result comes back with the id", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            new Bridge(core, NOW, url -> {}).onMessage("7\nChatSend\n[{\"a\":\"x\\ny\"},\"z\"]", out);
            same(core.calls, Arrays.asList("ChatSend [{\"a\":\"x\\ny\"},\"z\"]"), "calls");
            same(out.sent, Arrays.asList("ok\n7\n\"done\""), "answer");
        });

        test("an error of the core keeps its text", () -> {
            FakeCore core = new FakeCore();
            core.fail = new Exception("bridge: the method is not allowed: \"GetProfiles\"");
            Out out = new Out();
            new Bridge(core, NOW, url -> {}).onMessage("1\nGetProfiles\n[]", out);
            same(out.sent, Arrays.asList("err\n1\nbridge: the method is not allowed: \"GetProfiles\""), "answer");
        });

        test("a crash of the call answers the page instead of ending the app", () -> {
            FakeCore core = new FakeCore();
            core.crash = new IllegalStateException("secret detail");
            Out out = new Out();
            new Bridge(core, NOW, url -> {}).onMessage("2\nX\n[]", out);
            same(out.sent, Arrays.asList("err\n2\nthe call failed"), "answer");
        });

        // The named commands of the binding take a JSON object. The page must reach only the
        // allow list, which takes an array: anything else never gets to the core.
        test("only an argument array reaches the core", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {});
            for (String args : new String[] {"{}", "", "  ", "{\"text\":\"x\"}", " {\"a\":[1]}", "null", "\"[\""}) {
                bridge.onMessage("3\nchat_send\n" + args, out);
            }
            same(core.calls, new ArrayList<String>(), "calls");
            same(out.sent.size(), 7, "answers");
            for (String answer : out.sent) {
                same(answer, "err\n3\nthe arguments are not a list", "answer");
            }
        });

        test("a method name is a plain identifier", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {});
            char[] longName = new char[65];
            Arrays.fill(longName, 'a');
            for (String name : new String[] {"", "a b", "a.b", "a\"", "метод", new String(longName)}) {
                bridge.onMessage("4\n" + name + "\n[]", out);
            }
            same(core.calls, new ArrayList<String>(), "calls");
            same(out.sent.size(), 6, "answers");
        });

        test("a message without a call number is dropped", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {});
            for (String m : new String[] {null, "", "x", "x\nA\n[]", "-1\nA\n[]", "0\nA\n[]", "1\nA", "99999999999999999999\nA\n[]"}) {
                bridge.onMessage(m, out);
            }
            same(core.calls, new ArrayList<String>(), "calls");
            same(out.sent, new ArrayList<String>(), "answers");
        });

        test("a message over the limit is refused unread", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            char[] big = new char[Bridge.MAX_MESSAGE];
            Arrays.fill(big, 'a');
            new Bridge(core, NOW, url -> {}).onMessage("5\nA\n[\"" + new String(big) + "\"]", out);
            same(core.calls, new ArrayList<String>(), "calls");
            same(out.sent, Arrays.asList("err\n5\nthe call is too large"), "answer");
        });

        test("too many calls at once are refused, not queued without end", () -> {
            Out out = new Out();
            Executor full = r -> {
                throw new RejectedExecutionException();
            };
            new Bridge(new FakeCore(), full, url -> {}).onMessage("6\nA\n[]", out);
            same(out.sent, Arrays.asList("err\n6\nthe app is busy"), "answer");
        });

        test("only web links of other sites are opened", () -> {
            List<String> opened = new ArrayList<>();
            Bridge bridge = new Bridge(new FakeCore(), NOW, opened::add);
            for (String url : new String[] {"https://example.org/a?b=1", "http://example.org", "javascript:alert(1)",
                    "file:///data/data/x", "content://x", "intent://x#Intent;end", "echofog://join", "https://",
                    "https://app.echofog.invalid/index.html", "https://exa mple.org/", "",
                    "https://example.org/" + String.join("", Collections.nCopies(Bridge.MAX_LINK, "a"))}) {
                bridge.onMessage("open\n" + url, new Out());
            }
            same(opened, Arrays.asList("https://example.org/a?b=1", "http://example.org"), "opened");
        });

        test("an event is framed for the page", () ->
                same(Bridge.event("{\"kind\":\"x\"}"), "event\n{\"kind\":\"x\"}", "frame"));
    }

    private static void assetTests() {
        test("the app's own origin maps to its assets", () -> {
            same(Assets.pathFor("https", "app.echofog.invalid", "/"), "www/index.html", "root");
            same(Assets.pathFor("https", "app.echofog.invalid", ""), "www/index.html", "empty");
            same(Assets.pathFor("https", "app.echofog.invalid", "/assets/index.ab.js"), "www/assets/index.ab.js", "js");
        });

        test("nothing else maps to an asset", () -> {
            same(Assets.pathFor("http", "app.echofog.invalid", "/"), null, "clear text");
            same(Assets.pathFor("https", "example.org", "/index.html"), null, "another site");
            same(Assets.pathFor("https", "app.echofog.invalid.example.org", "/"), null, "a longer name");
            for (String path : new String[] {"/../secret", "/assets/../../x", "/./x", "//x", "/assets//x", "/a\\..\\x", "x", "/assets/"}) {
                same(Assets.pathFor("https", "app.echofog.invalid", path), null, path);
            }
            same(Assets.pathFor(null, null, null), null, "nothing");
        });

        test("scripts and styles get the types a module needs", () -> {
            same(Assets.mimeFor("www/assets/a.js"), "text/javascript", "js");
            same(Assets.mimeFor("www/a.mjs"), "text/javascript", "mjs");
            same(Assets.mimeFor("www/a.css"), "text/css", "css");
            same(Assets.mimeFor("www/index.html"), "text/html", "html");
            same(Assets.mimeFor("www/a.svg"), "image/svg+xml", "svg");
            same(Assets.mimeFor("www/a.png"), "image/png", "png");
            same(Assets.mimeFor("www/a.woff2"), "font/woff2", "font");
            same(Assets.mimeFor("www/a.wasm"), "application/wasm", "wasm");
            same(Assets.mimeFor("www/a"), "application/octet-stream", "unknown");
        });
    }

    private static SecretKey aesKey() throws GeneralSecurityException {
        KeyGenerator g = KeyGenerator.getInstance("AES");
        g.init(256);
        return g.generateKey();
    }

    private static boolean opens(SecretKey key, byte[] blob, byte[] entropy) {
        try {
            SealedBlob.open(key, blob, entropy);
            return true;
        } catch (GeneralSecurityException e) {
            return false;
        }
    }

    private static boolean contains(byte[] hay, byte[] needle) {
        for (int i = 0; i + needle.length <= hay.length; i++) {
            if (Arrays.equals(Arrays.copyOfRange(hay, i, i + needle.length), needle)) {
                return true;
            }
        }
        return false;
    }

    private static void blobTests() {
        byte[] secret = "twelve words of a recovery phrase".getBytes(StandardCharsets.UTF_8);
        byte[] entropy = "echofog/mobile/identity/v1".getBytes(StandardCharsets.UTF_8);

        test("a sealed secret opens with the same key and purpose, and is not in the blob", () -> {
            SecretKey key = aesKey();
            byte[] blob = SealedBlob.seal(key, secret, entropy);
            check(Arrays.equals(SealedBlob.open(key, blob, entropy), secret), "round trip");
            check(!contains(blob, secret), "the secret is in the blob");
            check(!Arrays.equals(blob, SealedBlob.seal(key, secret, entropy)), "two seals are equal: the IV repeats");
        });

        test("another purpose, another key or a changed byte does not open it", () -> {
            SecretKey key = aesKey();
            byte[] blob = SealedBlob.seal(key, secret, entropy);
            check(!opens(key, blob, "another purpose".getBytes(StandardCharsets.UTF_8)), "another purpose opened");
            check(!opens(aesKey(), blob, entropy), "another key opened");
            for (int i = 0; i < blob.length; i++) {
                byte[] bad = blob.clone();
                bad[i] ^= 1;
                check(!opens(key, bad, entropy), "a changed byte " + i + " opened");
            }
        });

        test("a short or foreign blob is refused", () -> {
            SecretKey key = aesKey();
            for (byte[] bad : new byte[][] {null, new byte[0], new byte[] {1}, new byte[] {1, 12}, new byte[29], new byte[64]}) {
                check(!opens(key, bad, entropy), "opened " + (bad == null ? "null" : bad.length + " bytes"));
            }
        });
    }

    /** A node whose stop can be held, and that records what was done to it, in order. */
    private static final class SlowNode implements CoreLifecycle.Node {
        final List<String> done = Collections.synchronizedList(new ArrayList<>());
        final CountDownLatch stopHeld = new CountDownLatch(1);
        volatile boolean holdStop;
        volatile Exception startFails;

        @Override
        public void start() throws Exception {
            if (startFails != null) {
                done.add("start failed");
                throw startFails;
            }
            done.add("start");
        }

        @Override
        public void stop() throws Exception {
            if (holdStop) {
                stopHeld.await(10, TimeUnit.SECONDS);
            }
            done.add("stop");
        }
    }

    private static String awaitError(CoreLifecycle life) {
        try {
            life.await(5);
            return null;
        } catch (Exception e) {
            return e.getMessage();
        }
    }

    private static void lifecycleTests() {
        // the service is destroyed and created again at once: the node must end up running
        test("a start that comes while a stop runs starts the node after it", () -> {
            SlowNode node = new SlowNode();
            CoreLifecycle life = new CoreLifecycle(node);
            life.start();
            same(awaitError(life), null, "first start");
            node.holdStop = true;
            life.stop();
            long before = System.nanoTime();
            life.start();
            life.stop();
            life.start();
            check(System.nanoTime() - before < TimeUnit.SECONDS.toNanos(1), "start or stop waited on the caller");
            node.stopHeld.countDown();
            same(awaitError(life), null, "the last start");
            same(node.done, Arrays.asList("start", "stop", "start", "stop", "start"), "order");
        });

        test("a call without a running core says so", () -> {
            SlowNode node = new SlowNode();
            CoreLifecycle life = new CoreLifecycle(node);
            same(awaitError(life), "the core did not start: it is not running", "before any start");
            life.start();
            life.stop();
            same(awaitError(life), "the core did not start: it is not running", "after a stop");
        });

        test("a failed start is reported to every call and can be tried again", () -> {
            SlowNode node = new SlowNode();
            node.startFails = new Exception("mobile: store: broken");
            CoreLifecycle life = new CoreLifecycle(node);
            life.start();
            same(awaitError(life), "the core did not start: mobile: store: broken", "first call");
            same(awaitError(life), "the core did not start: mobile: store: broken", "second call");
            node.startFails = null;
            life.start();
            same(awaitError(life), null, "after another start");
            life.start();
            same(awaitError(life), null, "a start of a running node");
            same(node.done, Arrays.asList("start failed", "start"), "one start of a running node");
        });

        test("a start that hangs does not hold the caller of a call for ever", () -> {
            CountDownLatch never = new CountDownLatch(1);
            CoreLifecycle life = new CoreLifecycle(new CoreLifecycle.Node() {
                @Override
                public void start() throws Exception {
                    never.await();
                }

                @Override
                public void stop() {}
            });
            life.start();
            try {
                life.await(1);
                check(false, "no error");
            } catch (Exception e) {
                same(e.getMessage(), "the core did not start in time", "error");
            }
            never.countDown();
        });
    }

    public static void main(String[] args) {
        lifecycleTests();
        bridgeTests();
        assetTests();
        blobTests();
        System.out.println(failures == 0 ? "OK" : failures + " failure(s)");
        System.exit(failures == 0 ? 0 : 1);
    }
}
