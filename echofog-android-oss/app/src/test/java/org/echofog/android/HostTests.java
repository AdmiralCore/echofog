package org.echofog.android;

import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.security.GeneralSecurityException;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Random;
import java.util.Set;
import java.util.concurrent.CompletableFuture;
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
        String result = "\"done\"";

        @Override
        public String call(String method, String args) throws Exception {
            calls.add(method + " " + args);
            if (crash != null) {
                throw crash;
            }
            if (fail != null) {
                throw fail;
            }
            return result;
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
    private static final Bridge.Host NO_HOST = (name, reply) -> {};

    private static void bridgeTests() {
        test("a call reaches the core and its result comes back with the id", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            new Bridge(core, NOW, url -> {}, NO_HOST).onMessage("7\nChatSend\n[{\"a\":\"x\\ny\"},\"z\"]", out);
            same(core.calls, Arrays.asList("ChatSend [{\"a\":\"x\\ny\"},\"z\"]"), "calls");
            same(out.sent, Arrays.asList("ok\n7\n\"done\""), "answer");
        });

        test("an error of the core keeps its text", () -> {
            FakeCore core = new FakeCore();
            core.fail = new Exception("bridge: the method is not allowed: \"GetProfiles\"");
            Out out = new Out();
            new Bridge(core, NOW, url -> {}, NO_HOST).onMessage("1\nGetProfiles\n[]", out);
            same(out.sent, Arrays.asList("err\n1\nbridge: the method is not allowed: \"GetProfiles\""), "answer");
        });

        test("a crash of the call answers the page instead of ending the app", () -> {
            FakeCore core = new FakeCore();
            core.crash = new IllegalStateException("secret detail");
            Out out = new Out();
            new Bridge(core, NOW, url -> {}, NO_HOST).onMessage("2\nX\n[]", out);
            same(out.sent, Arrays.asList("err\n2\nthe call failed"), "answer");
        });

        // The named commands of the binding take a JSON object. The page must reach only the
        // allow list, which takes an array: anything else never gets to the core.
        test("only an argument array reaches the core", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, NO_HOST);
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
            Bridge bridge = new Bridge(core, NOW, url -> {}, NO_HOST);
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
            Bridge bridge = new Bridge(core, NOW, url -> {}, NO_HOST);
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
            new Bridge(core, NOW, url -> {}, NO_HOST).onMessage("5\nA\n[\"" + new String(big) + "\"]", out);
            same(core.calls, new ArrayList<String>(), "calls");
            same(out.sent, Arrays.asList("err\n5\nthe call is too large"), "answer");
        });

        test("too many calls at once are refused, not queued without end", () -> {
            Out out = new Out();
            Executor full = r -> {
                throw new RejectedExecutionException();
            };
            new Bridge(new FakeCore(), full, url -> {}, NO_HOST).onMessage("6\nA\n[]", out);
            same(out.sent, Arrays.asList("err\n6\nthe app is busy"), "answer");
        });

        test("only web links of other sites are opened", () -> {
            List<String> opened = new ArrayList<>();
            Bridge bridge = new Bridge(new FakeCore(), NOW, opened::add, NO_HOST);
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

    private static void hostRequestTests() {
        test("the page asks the host about staying connected; the core never sees it", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            List<String> asked = new ArrayList<>();
            Bridge bridge = new Bridge(core, NOW, url -> {}, (name, reply) -> {
                asked.add(name);
                reply.ok(name.equals("connection.off") ? "false" : "true");
            });
            bridge.onMessage("host\n3\nconnection", out);
            bridge.onMessage("host\n4\nconnection.ask", out);
            bridge.onMessage("host\n5\nconnection.off", out);
            same(asked, Arrays.asList("connection", "connection.ask", "connection.off"), "asked");
            same(out.sent, Arrays.asList("ok\n3\ntrue", "ok\n4\ntrue", "ok\n5\nfalse"), "answers");
            same(core.calls, new ArrayList<String>(), "calls of the core");
        });

        // consent is given in the host's own dialog only: there is no request that grants it
        test("the page has no request that grants anything, and unknown ones are refused", () -> {
            Out out = new Out();
            List<String> asked = new ArrayList<>();
            Bridge bridge = new Bridge(new FakeCore(), NOW, url -> {}, (name, reply) -> asked.add(name));
            for (String m : new String[] {"host\n1\nconnection.on", "host\n2\nconnection.grant", "host\n3\n",
                    "host\n4\nconnection\ntrue", "host\nx\nconnection", "host\n", "host\n0\nconnection"}) {
                bridge.onMessage(m, out);
            }
            same(asked, new ArrayList<String>(), "reached the host");
            for (String answer : out.sent) {
                check(answer.startsWith("err\n"), "answered " + answer);
            }
        });
    }

    private static final byte[] JPEG = {(byte) 0xff, (byte) 0xd8, (byte) 0xff, (byte) 0xe0, 1, 2, 3, 4, 5, 6, 7, 8, 9};

    private static final class FakeChooser implements AvatarPick.Chooser {
        int opened;
        boolean can = true;

        @Override
        public boolean open() {
            opened++;
            return can;
        }
    }

    private static AvatarPick.Source bytes(byte[] b) {
        return () -> new java.io.ByteArrayInputStream(b);
    }

    private static String picture(byte[] b) {
        return "{\"data\":\"" + java.util.Base64.getEncoder().encodeToString(b) + "\"}";
    }

    // 863: the picture of the own profile comes from the system's picker through the host
    private static void avatarTests() {
        String uri = "content://media/picker/0/secret-folder/photo-of-home.jpg";
        test("the page gets the bytes of the picked picture and nothing else", () -> {
            FakeChooser chooser = new FakeChooser();
            AvatarPick pick = new AvatarPick(chooser, "org.echofog.android");
            List<String> got = new ArrayList<>();
            pick.request(got::add);
            same(chooser.opened, 1, "pickers");
            pick.picked(uri, bytes(JPEG));
            same(got, Arrays.asList(picture(JPEG)), "the answer");
            pick.picked(uri, bytes(JPEG));
            same(got.size(), 1, "answers");
        });

        test("a picture of the work profile, written with the user before the provider, is read", () -> {
            AvatarPick pick = new AvatarPick(new FakeChooser(), "org.echofog.android");
            List<String> got = new ArrayList<>();
            pick.request(got::add);
            pick.picked("content://10@media/picker/0/photo.jpg", bytes(JPEG));
            same(got, Arrays.asList(picture(JPEG)), "the answer");
        });

        test("only a file the picker lends is read", () -> {
            for (String bad : new String[] {"file:///data/data/org.echofog.android/files/secret",
                    "content://org.echofog.android.files/secret", "content://10%40org.echofog.android/secret", "content://org%2Eechofog.android.files/secret",
                    "content://ORG.ECHOFOG.ANDROID.files/secret", "content://user@org.echofog.android/secret",
                    "/data/secret", "content:secret"}) {
                AvatarPick pick = new AvatarPick(new FakeChooser(), "org.echofog.android");
                List<String> got = new ArrayList<>();
                pick.request(got::add);
                int[] opened = {0};
                pick.picked(bad, () -> {
                    opened[0]++;
                    return new java.io.ByteArrayInputStream(JPEG);
                });
                same(got, Arrays.asList("{\"error\":\"unreadable\"}"), "the answer for " + bad);
                same(opened[0], 0, "reads of " + bad);
            }
        });

        test("what is no picture, too large or unreadable is said by a word", () -> {
            byte[] large = Arrays.copyOf(JPEG, AvatarPick.MAX_BYTES + 1);
            AvatarPick.Source[] sources = {bytes("GIF89a-secret".getBytes()), bytes(large), () -> {
                throw new java.io.IOException("no access to " + uri);
            }};
            String[] words = {"badType", "tooBig", "unreadable"};
            for (int i = 0; i < words.length; i++) {
                AvatarPick pick = new AvatarPick(new FakeChooser(), "org.echofog.android");
                List<String> got = new ArrayList<>();
                pick.request(got::add);
                pick.picked(uri, sources[i]);
                same(got, Arrays.asList("{\"error\":\"" + words[i] + "\"}"), "the answer");
            }
        });

        test("one picker at a time, and a closed or missing one answers", () -> {
            FakeChooser chooser = new FakeChooser();
            AvatarPick pick = new AvatarPick(chooser, "org.echofog.android");
            List<String> first = new ArrayList<>();
            List<String> second = new ArrayList<>();
            pick.request(first::add);
            pick.request(second::add);
            same(chooser.opened, 1, "pickers");
            same(second, Arrays.asList("{\"cancelled\":true}"), "the second");
            pick.picked(null, null);
            same(first, Arrays.asList("{\"cancelled\":true}"), "nothing picked");
            chooser.can = false;
            List<String> third = new ArrayList<>();
            pick.request(third::add);
            same(third, Arrays.asList("{\"error\":\"unreadable\"}"), "no picker");
            chooser.can = true;
            List<String> gone = new ArrayList<>();
            pick.request(gone::add);
            pick.drop();
            pick.picked(uri, bytes(JPEG));
            same(gone, new ArrayList<String>(), "a page that is gone");
        });

        test("the page may ask the host for a picture", () -> {
            List<String> asked = new ArrayList<>();
            Out out = new Out();
            new Bridge(new FakeCore(), NOW, url -> {}, (name, reply) -> {
                asked.add(name);
                reply.ok("{\"cancelled\":true}");
            }).onMessage("host\n4\navatar.pick", out);
            same(asked, Arrays.asList("avatar.pick"), "asked");
            same(out.sent, Arrays.asList("ok\n4\n{\"cancelled\":true}"), "answer");
        });

        test("letting the spaces add this account waits for the host's yes, closing it does not", () -> {
            for (String args : new String[] {"[true]", " [ true ] ", "[false,true]", "[\"x\"]"}) {
                FakeCore core = new FakeCore();
                AskingHost host = new AskingHost();
                new Bridge(core, NOW, url -> {}, host).onMessage("5\nSetAllowContactFromSpaces\n" + args, new Out());
                same(host.asked.size(), 1, "asked for " + args);
                same(core.calls, new ArrayList<String>(), "calls before the answer");
            }
            FakeCore core = new FakeCore();
            AskingHost host = new AskingHost();
            new Bridge(core, NOW, url -> {}, host).onMessage("6\nSetAllowContactFromSpaces\n[false]", new Out());
            same(host.asked, new ArrayList<String>(), "asked");
            same(core.calls, Arrays.asList("SetAllowContactFromSpaces [false]"), "calls");
        });
    }

    // a host that records what it is asked to confirm and answers when the test says so
    private static final class AskingHost implements Bridge.Host {
        final List<String> asked = new ArrayList<>();
        Bridge.Confirmation last;

        @Override
        public void request(String name, Bridge.Reply reply) {}

        @Override
        public void confirm(String method, String args, Bridge.Confirmation answer) {
            asked.add(method + " " + args);
            last = answer;
        }
    }

    // E19-4b: before the account is made the user types a few words of the phrase just shown.
    private static void quizTests() {
        String[] words = "alfa bravo charlie delta echo foxtrot golf hotel india juliet kilo lima".split(" ");
        test("the quiz asks three different words, in their order", () -> {
            Set<String> seen = new HashSet<>();
            for (long seed = 0; seed < 200; seed++) {
                int[] at = new PhraseQuiz(words, new Random(seed)).positions();
                same(at.length, PhraseQuiz.ASKED, "how many");
                for (int i = 0; i < at.length; i++) {
                    check(at[i] >= 0 && at[i] < words.length, "in the phrase: " + at[i]);
                    check(i == 0 || at[i] > at[i - 1], "ascending and different: " + Arrays.toString(at));
                }
                seen.add(Arrays.toString(at));
            }
            check(seen.size() > 20, "the words asked vary: " + seen.size());
        });
        test("only the words themselves pass the quiz", () -> {
            PhraseQuiz quiz = new PhraseQuiz(words, new Random(7));
            int[] at = quiz.positions();
            String[] right = {words[at[0]], " " + words[at[1]].toUpperCase(Locale.ROOT) + "\n", words[at[2]]};
            check(quiz.passes(right), "the words, however typed");
            for (int i = 0; i < right.length; i++) {
                String[] wrong = right.clone();
                wrong[i] = "zulu";
                check(!quiz.passes(wrong), "a wrong word at " + i);
                wrong[i] = "";
                check(!quiz.passes(wrong), "no word at " + i);
            }
            check(!quiz.passes(new String[] {right[1], right[0], right[2]}), "out of order");
            check(!quiz.passes(new String[] {right[0], right[1]}), "too few");
            check(!quiz.passes(new String[] {null, right[1], right[2]}), "null");
        });
        test("the quiz keeps its own copy of the positions", () -> {
            PhraseQuiz quiz = new PhraseQuiz(words, new Random(3));
            int[] at = quiz.positions();
            int first = at[0];
            at[0] = 99;
            same(quiz.positions()[0], first, "unchanged");
        });
    }

    // A script in the page could point the app at another entry node, or tell it another country:
    // what changes how the app reaches the network is confirmed in the host's own dialog.
    private static void confirmTests() {
        // adding a contact dials the node the link names, and lets that node in
        test("a call that changes the way into the network waits for the host's yes", () -> {
            for (String method : new String[] {"SetCountry", "AddBootstrapNode", "RemoveBootstrapNode",
                    "AddContactByKey", "JoinInvite", "AcceptMessageRequest",
                    "JoinGroup", "TransferGroupOwnership", "RevokeContactLink",
                    "LeaveGroup", "RemoveGroupMember", "AddContactFromSpace"}) {
                FakeCore core = new FakeCore();
                Out out = new Out();
                AskingHost host = new AskingHost();
                new Bridge(core, NOW, url -> {}, host).onMessage("8\n" + method + "\n[\"x\"]", out);
                same(host.asked, Arrays.asList(method + " [\"x\"]"), "asked");
                same(core.calls, new ArrayList<String>(), "calls before the answer");
                same(out.sent, new ArrayList<String>(), "answers before the answer");
                host.last.yes();
                same(core.calls, Arrays.asList(method + " [\"x\"]"), "calls after yes");
                same(out.sent, Arrays.asList("ok\n8\n\"done\""), "answer");
            }
        });

        test("a refusal reaches the page and never the core", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            AskingHost host = new AskingHost();
            new Bridge(core, NOW, url -> {}, host).onMessage("9\nAddBootstrapNode\n[\"x\"]", out);
            host.last.no("Cancelled");
            same(core.calls, new ArrayList<String>(), "calls");
            same(out.sent, Arrays.asList("err\n9\nCancelled"), "answer");
        });

        test("an answer counts once", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            AskingHost host = new AskingHost();
            new Bridge(core, NOW, url -> {}, host).onMessage("10\nSetCountry\n[\"de\"]", out);
            host.last.yes();
            host.last.yes();
            host.last.no("Cancelled");
            same(core.calls.size(), 1, "calls");
            same(out.sent.size(), 1, "answers");
        });

        test("a host with no dialog refuses", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            new Bridge(core, NOW, url -> {}, NO_HOST).onMessage("11\nAddBootstrapNode\n[\"x\"]", out);
            same(core.calls, new ArrayList<String>(), "calls");
            check(out.sent.size() == 1 && out.sent.get(0).startsWith("err\n11\n"), "answered " + out.sent);
        });

        test("every other call goes straight to the core", () -> {
            FakeCore core = new FakeCore();
            AskingHost host = new AskingHost();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            for (String method : new String[] {"GetCountry", "GetBootstrapNodes", "CheckBootstrapNode", "PhoneSend"}) {
                bridge.onMessage("12\n" + method + "\n[]", new Out());
            }
            same(host.asked, new ArrayList<String>(), "asked");
            same(core.calls.size(), 4, "calls");
        });

    }

    // A window made again while the keystore works must find the same sealing going on, not offer
    // to make another account.
    private static void sealingTests() {
        test("while an account is being sealed there is that one and no other", () -> {
            Sealing sealing = new Sealing();
            List<Runnable> queued = new ArrayList<>();
            List<String> ran = new ArrayList<>();
            check(sealing.running() == null, "at first");
            CompletableFuture<String> first = sealing.start(queued::add, () -> {
                ran.add("first");
                return null;
            });
            CompletableFuture<String> second = sealing.start(queued::add, () -> {
                ran.add("second");
                return null;
            });
            check(first == second, "a second start did not join the first");
            check(sealing.running() == first, "running");
            same(queued.size(), 1, "jobs");
            queued.get(0).run();
            same(ran, Arrays.asList("first"), "ran");
            check(first.isDone() && first.get() == null, "ended well");
            check(sealing.running() == null, "after the end");
        });

        test("a failed or crashed sealing ends with a text, and another can start", () -> {
            Sealing sealing = new Sealing();
            same(sealing.start(NOW, () -> "mobile: broken").get(5, TimeUnit.SECONDS), "mobile: broken", "failure");
            String crash = sealing.start(NOW, () -> {
                throw new IllegalStateException("secret detail");
            }).get(5, TimeUnit.SECONDS);
            same(crash, "IllegalStateException", "a crash is named by its type only");
            check(sealing.running() == null, "after a crash");
            Executor full = r -> {
                throw new RejectedExecutionException();
            };
            check(sealing.start(full, () -> null).get(5, TimeUnit.SECONDS) != null, "a job that never ran is no success");
        });
    }

    private static void phraseTests() {
        test("the codes of the phrase check become what is wrong and where", () -> {
            same(PhraseProblem.of("").kind, PhraseProblem.Kind.NONE, "fine");
            same(PhraseProblem.of("count:7").kind, PhraseProblem.Kind.COUNT, "count");
            same(PhraseProblem.of("count:7").number, 7, "how many");
            same(PhraseProblem.of("word:12").kind, PhraseProblem.Kind.WORD, "word");
            same(PhraseProblem.of("word:12").number, 12, "which");
            same(PhraseProblem.of("checksum").kind, PhraseProblem.Kind.CHECKSUM, "checksum");
            // anything the host does not know is a problem, never "fine"
            for (String odd : new String[] {null, "word:", "count:x", "word:-1", "boom", "checksum:1"}) {
                same(PhraseProblem.of(odd).kind, PhraseProblem.Kind.OTHER, String.valueOf(odd));
            }
        });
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

    private static String awaitError(CoreLifecycle life) {
        try {
            life.await(5);
            return null;
        } catch (Exception e) {
            return e.getMessage();
        }
    }

    private static void lifecycleTests() {
        test("steps queued after a start run after it, in order, and a failing one is passed over", () -> {
            List<String> done = Collections.synchronizedList(new ArrayList<>());
            CountDownLatch gate = new CountDownLatch(1);
            CountDownLatch last = new CountDownLatch(1);
            CoreLifecycle life = new CoreLifecycle(() -> {
                gate.await(10, TimeUnit.SECONDS);
                done.add("start");
            });
            long before = System.nanoTime();
            life.start();
            life.then(() -> {
                done.add("one");
                throw new Exception("this step fails");
            });
            life.then(() -> {
                done.add("two");
                last.countDown();
            });
            check(System.nanoTime() - before < TimeUnit.SECONDS.toNanos(1), "the caller waited");
            gate.countDown();
            check(last.await(5, TimeUnit.SECONDS), "the last step did not run");
            same(done, Arrays.asList("start", "one", "two"), "order");
        });

        test("a call before any start says so", () ->
                same(awaitError(new CoreLifecycle(() -> {})), "the core did not start: it is not running", "error"));

        test("a failed start is reported to every call and can be tried again", () -> {
            List<String> done = new ArrayList<>();
            boolean[] broken = {true};
            CoreLifecycle life = new CoreLifecycle(() -> {
                if (broken[0]) {
                    done.add("start failed");
                    throw new Exception("mobile: store: broken");
                }
                done.add("start");
            });
            life.start();
            same(awaitError(life), "the core did not start: mobile: store: broken", "first call");
            same(awaitError(life), "the core did not start: mobile: store: broken", "second call");
            broken[0] = false;
            life.start();
            same(awaitError(life), null, "after another start");
            life.start();
            same(awaitError(life), null, "a start of a running core");
            same(done, Arrays.asList("start failed", "start"), "one start of a running core");
        });

        test("a start that hangs does not hold the caller of a call for ever", () -> {
            CountDownLatch never = new CountDownLatch(1);
            CoreLifecycle life = new CoreLifecycle(never::await);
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

    /** Records the states given to the core and holds the delayed changes until the test lets time pass. */
    private static final class Clockwork implements CoreState.Core, CoreState.Timer {
        final List<String> applied = new ArrayList<>();
        final List<Runnable> due = new ArrayList<>();
        long lastDelay;

        @Override
        public void apply(String state) {
            applied.add(state);
        }

        @Override
        public Runnable after(long ms, Runnable task) {
            lastDelay = ms;
            due.add(task);
            return () -> due.remove(task);
        }

        void pass() {
            List<Runnable> now = new ArrayList<>(due);
            due.clear();
            now.forEach(Runnable::run);
        }
    }


    // 985: the microphone of a voice message is the host's own: a press of the user, an indicator, the end in the background
    private static final class FakeVoicePhone implements VoiceGate.Phone {
        boolean allowed = true;
        int asked;
        final List<Boolean> indicator = new ArrayList<>();
        final List<String> told = new ArrayList<>();
        int dropped;

        @Override
        public boolean micAllowed() {
            return allowed;
        }

        @Override
        public void askMic() {
            asked++;
        }

        @Override
        public void indicator(boolean on) {
            indicator.add(on);
        }

        @Override
        public void tellPage(String event) {
            told.add(event);
        }

        @Override
        public void dropPage() {
            dropped++;
        }
    }

    private static final class FakeGrant implements CallGate.Grant {
        final List<String> given = new ArrayList<>();
        int denied;

        @Override
        public void grant(String[] resources) {
            given.addAll(Arrays.asList(resources));
        }

        @Override
        public void deny() {
            denied++;
        }
    }

    private static void voiceTests() {
        final String mic = "android.webkit.resource.AUDIO_CAPTURE";
        final String own = Assets.ORIGIN;
        test("no recording begins without a press of the user", () -> {
            Clockwork c = new Clockwork();
            FakeVoicePhone phone = new FakeVoicePhone();
            long[] now = {100_000};
            VoiceGate gate = new VoiceGate(phone, c, () -> now[0]);
            List<String> got = new ArrayList<>();
            gate.arm(got::add); // the page asks on its own: no touch was ever made
            same(got, Arrays.asList("{\"error\":\"gesture\"}"), "the answer");
            gate.touch(true);
            gate.touch(false);
            now[0] += VoiceGate.GESTURE_MS + 1; // the press was long ago
            got.clear();
            gate.arm(got::add);
            same(got, Arrays.asList("{\"error\":\"gesture\"}"), "an old press");
            same(phone.indicator.size(), 0, "no indicator");
            same(phone.asked, 0, "the permission is not asked for");
            FakeGrant grant = new FakeGrant();
            same(gate.microphone(own, new String[] {mic}, grant), false, "nothing is armed: the question is the call's");
            same(grant.given.size(), 0, "nothing granted");
        });
        test("a press arms one recording: the indicator, one grant of the microphone only to the own page", () -> {
            Clockwork c = new Clockwork();
            FakeVoicePhone phone = new FakeVoicePhone();
            long[] now = {100_000};
            VoiceGate gate = new VoiceGate(phone, c, () -> now[0]);
            gate.touch(true); // the finger is still down
            List<String> got = new ArrayList<>();
            gate.arm(got::add);
            same(got, Arrays.asList("{\"ok\":true}"), "armed");
            same(phone.indicator, Arrays.asList(true), "the indicator is on");
            FakeGrant other = new FakeGrant();
            same(gate.microphone("https://elsewhere.example", new String[] {mic}, other), false, "another origin");
            same(gate.microphone(own, new String[] {mic, "android.webkit.resource.VIDEO_CAPTURE"}, other), false, "with a camera");
            FakeGrant grant = new FakeGrant();
            same(gate.microphone(own, new String[] {mic}, grant), true, "the voice takes it");
            same(grant.given, Arrays.asList(mic), "the microphone only");
            FakeGrant again = new FakeGrant();
            same(gate.microphone(own, new String[] {mic}, again), false, "one grant for one press");
            got.clear();
            gate.done(got::add);
            same(got, Arrays.asList("{\"ok\":true}"), "done");
            same(phone.indicator, Arrays.asList(true, false), "the indicator is off");
        });
        test("the permission is asked for at the press, and a refusal is said", () -> {
            Clockwork c = new Clockwork();
            FakeVoicePhone phone = new FakeVoicePhone();
            phone.allowed = false;
            VoiceGate gate = new VoiceGate(phone, c, () -> 5L);
            gate.touch(true);
            List<String> got = new ArrayList<>();
            gate.arm(got::add);
            same(phone.asked, 1, "asked");
            same(got.size(), 0, "waits for the answer");
            same(phone.indicator.size(), 0, "no indicator before the yes");
            phone.allowed = true;
            gate.micAnswered();
            same(got, Arrays.asList("{\"ok\":true}"), "armed after the yes");
            gate.done(x -> {});
            phone.allowed = false;
            gate.touch(true);
            got.clear();
            gate.arm(got::add);
            gate.micAnswered();
            same(got, Arrays.asList("{\"error\":\"denied\"}"), "a no");
            same(phone.indicator, Arrays.asList(true, false), "no indicator for a no");
        });
        test("the app leaving the front stops the recording: the page is told, and the page is dropped if it does not", () -> {
            Clockwork c = new Clockwork();
            FakeVoicePhone phone = new FakeVoicePhone();
            VoiceGate gate = new VoiceGate(phone, c, () -> 5L);
            gate.touch(true);
            gate.arm(x -> {});
            gate.microphone(own, new String[] {mic}, new FakeGrant());
            gate.background();
            same(phone.told, Arrays.asList("{\"event\":\"voice:stop\"}"), "the page is told");
            same(phone.dropped, 0, "not yet");
            c.pass(); // the page did not answer
            same(phone.dropped, 1, "the page is loaded anew: what it captures stops");
            same(phone.indicator, Arrays.asList(true, false), "the indicator is off");
            FakeGrant late = new FakeGrant();
            same(gate.microphone(own, new String[] {mic}, late), false, "nothing is armed any more");
        });
        test("a page that ends its recording after the stop is not dropped", () -> {
            Clockwork c = new Clockwork();
            FakeVoicePhone phone = new FakeVoicePhone();
            VoiceGate gate = new VoiceGate(phone, c, () -> 5L);
            gate.touch(true);
            gate.arm(x -> {});
            gate.microphone(own, new String[] {mic}, new FakeGrant());
            gate.background();
            gate.done(x -> {});
            c.pass();
            same(phone.dropped, 0, "left alone");
        });
        test("an armed press that the page never uses ends by itself", () -> {
            Clockwork c = new Clockwork();
            FakeVoicePhone phone = new FakeVoicePhone();
            VoiceGate gate = new VoiceGate(phone, c, () -> 5L);
            gate.touch(true);
            gate.arm(x -> {});
            c.pass();
            same(phone.indicator, Arrays.asList(true, false), "the indicator is off");
            same(gate.microphone(own, new String[] {mic}, new FakeGrant()), false, "no grant for it");
        });
        test("the voice does not touch the call: the gate of calls is not asked", () -> {
            Clockwork c = new Clockwork();
            FakeVoicePhone phone = new FakeVoicePhone();
            VoiceGate gate = new VoiceGate(phone, c, () -> 5L);
            gate.touch(true);
            List<String> got = new ArrayList<>();
            gate.arm(got::add);
            gate.arm(got::add); // a second press while one recording runs
            same(got, Arrays.asList("{\"ok\":true}", "{\"error\":\"busy\"}"), "one at a time");
        });
    }

    private static void stateTests() {
        test("the window in front is the foreground, at once", () -> {
            Clockwork c = new Clockwork();
            CoreState state = new CoreState(c, c);
            state.coreStarted("foreground"); // nothing is shown and no service: a scheduled job started the core
            same(c.applied, Arrays.asList("suspended"), "a core nobody asked to stay connected");
            state.window(true);
            same(c.applied, Arrays.asList("suspended", "foreground"), "the window opened");
        });

        test("a hidden window with the service is limited, after a grace time", () -> {
            Clockwork c = new Clockwork();
            CoreState state = new CoreState(c, c);
            state.window(true);
            state.service(true);
            state.coreStarted("foreground");
            state.window(false);
            same(c.applied, new ArrayList<String>(), "at once");
            same(c.lastDelay, CoreState.GRACE_MS, "grace");
            c.pass();
            same(c.applied, Arrays.asList("standby"), "after the grace time");
        });

        test("a window that comes back within the grace time changes nothing", () -> {
            Clockwork c = new Clockwork();
            CoreState state = new CoreState(c, c);
            state.window(true);
            state.service(true);
            state.coreStarted("foreground");
            for (int i = 0; i < 3; i++) {
                state.window(false);
                state.window(true);
            }
            same(c.due.size(), 0, "changes still due");
            c.pass();
            same(c.applied, new ArrayList<String>(), "applied");
        });

        test("without the service a hidden window suspends the core; the service back lifts it", () -> {
            Clockwork c = new Clockwork();
            CoreState state = new CoreState(c, c);
            state.window(true);
            state.service(true);
            state.coreStarted("foreground");
            state.window(false);
            state.service(false); // the user switched "stay connected" off before the grace time ended
            c.pass();
            same(c.applied, Arrays.asList("suspended"), "one change, to where things stand");
            state.service(true);
            c.pass();
            same(c.applied, Arrays.asList("suspended", "standby"), "the service came back");
        });

        test("a core started again gets the state that holds now", () -> {
            Clockwork c = new Clockwork();
            CoreState state = new CoreState(c, c);
            state.service(true);
            c.pass();
            c.applied.clear();
            state.coreStarted("foreground");
            same(c.applied, Arrays.asList("standby"), "told again, at once");
            same(c.due.size(), 0, "changes still due");
        });

        test("a core started suspended is told what has changed since", () -> {
            Clockwork c = new Clockwork();
            CoreState state = new CoreState(c, c);
            same(state.current(), "suspended", "nothing shown, no service");
            String startedAs = state.current();
            state.window(true); // the window opened while the core was starting
            c.applied.clear();
            state.coreStarted(startedAs);
            same(c.applied, Arrays.asList("foreground"), "told");
            c.applied.clear();
            state.coreStarted("foreground");
            same(c.applied, new ArrayList<String>(), "nothing to tell");
        });

        test("a delayed step that runs after it was called off does nothing", () -> {
            Clockwork c = new Clockwork();
            CoreState state = new CoreState(c, c);
            state.window(true);
            state.service(true);
            state.window(false);
            Runnable late = c.due.get(0);
            state.window(true);
            late.run(); // the system may run what was already on its way
            same(c.applied, new ArrayList<String>(), "applied");
        });

        test("what is shown and what runs are told apart", () -> {
            Clockwork c = new Clockwork();
            CoreState state = new CoreState(c, c);
            check(!state.windowVisible() && !state.serviceAlive(), "at the start");
            state.service(true);
            check(state.serviceAlive() && !state.windowVisible(), "the service");
            state.window(true);
            check(state.windowVisible(), "the window");
        });
    }

    private static void alertTests() {
        test("the two signals make their own notices, and only while the window is hidden", () -> {
            String message = "{\"kind\":\"message.new\",\"source\":\"chat\"}"; // as mobile/delivery.go
            String request = "{\"kind\":\"message.request\",\"source\":\"chat\"}";
            same(Alerts.of(message, false), Alerts.Notice.MESSAGE, "a message");
            same(Alerts.of(request, false), Alerts.Notice.REQUEST, "a stranger's request");
            same(Alerts.of(message, true), Alerts.Notice.NONE, "the window shows the message itself");
            same(Alerts.of(request, true), Alerts.Notice.NONE, "and the request");
            // a message that names the user: its own event (mobile/delivery.go newMentionEvent), with nothing of the message
            String named = "{\"kind\":\"message.new\",\"source\":\"chat\",\"loud\":true}";
            same(Alerts.NEW_MENTION, named, "the event the core sends");
            same(Alerts.of(named, false), Alerts.Notice.MENTION, "a message that names the user");
            same(Alerts.of(named, true), Alerts.Notice.NONE, "the window shows it itself");
            for (String other : new String[] {null, "", "{}", "{\"kind\":\"chat.changed\",\"source\":\"chat\"}",
                    "{\"text\":\"message.new\"}", message + " "}) {
                same(Alerts.of(other, false), Alerts.Notice.NONE, "announced " + other);
            }
        });
    }

    // PHONE-NOTIFY-REPLY-1: one notification per chat, and the actions kept while the core is down
    private static void chatNoticeTests() {
        test("no Russian text outside values-ru", () -> {
            try (java.util.stream.Stream<java.nio.file.Path> files = java.nio.file.Files.walk(java.nio.file.Paths.get("main"))) {
                for (java.nio.file.Path file : (Iterable<java.nio.file.Path>) files::iterator) {
                    String name = file.toString().replace('\\', '/');
                    if (!name.matches(".*\\.(java|kt|xml)") || name.contains("/values-ru/")) {
                        continue;
                    }
                    String text = new String(java.nio.file.Files.readAllBytes(file), java.nio.charset.StandardCharsets.UTF_8);
                    check(text.chars().noneMatch(c -> Character.UnicodeBlock.of(c) == Character.UnicodeBlock.CYRILLIC), name);
                }
            }
        });
        test("labels the core wrote are said in the words of the phone", () -> {
            java.util.Map<String, String> fields = new java.util.HashMap<>();
            fields.put("name", "stored name");
            fields.put("contact", "1a2b3c");
            fields.put("author", "stored author");
            fields.put("authorContact", "4d5e6f");
            fields.put("text", "stored text");
            fields.put("album", "3");
            ChatNotices.say(fields, "Contact %s", "Album: %s");
            same(fields.get("name"), "Contact 1a2b3c", "name");
            same(fields.get("author"), "Contact 4d5e6f", "author");
            same(fields.get("text"), "Album: 3", "text");
            java.util.Map<String, String> own = new java.util.HashMap<>();
            own.put("name", "Ann");
            ChatNotices.say(own, "Contact %s", "Album: %s");
            same(own.get("name"), "Ann", "a name of a person stays");
            check(!own.containsKey("text"), "no text appears from nothing");
        });
        test("a Russian text of the core is not shown on a phone in another language", () -> {
            String russian = new String(Character.toChars(0x43d)) + new String(Character.toChars(0x435));
            same(CoreText.shown(russian, false, "refused"), "refused", "english phone");
            same(CoreText.shown(russian, true, "refused"), russian, "russian phone");
            same(CoreText.shown("bad link", false, "refused"), "bad link", "latin text");
            same(CoreText.shown(null, false, "refused"), "refused", "no text");
        });
        test("an event with its chat is a message, and makes one notice per chat with its last five lines", () -> {
            String head = "{\"kind\":\"message.new\",\"source\":\"chat\"";
            String hidden = head + ",\"chatKind\":\"dm\",\"chat\":\"c1\",\"msg\":\"m1\"}";
            same(Alerts.of(hidden, false), Alerts.Notice.MESSAGE, "a message with its chat");
            same(Alerts.of(head + ",\"loud\":true,\"chat\":\"c1\"}", false), Alerts.Notice.MENTION, "a mention");
            same(Alerts.of(head + ",\"text\":\"\\\"loud\\\":true\"}", false), Alerts.Notice.MESSAGE, "words of the text are no flag");
            ChatNotices chats = new ChatNotices();
            ChatNotices.Chat a = chats.add(ChatNotices.parse(hidden));
            check(a.name == null && a.lines.isEmpty() && a.count == 1, "nothing of the message without the choice");
            ChatNotices.Chat last = null;
            for (int i = 0; i < 7; i++) {
                last = chats.add(ChatNotices.parse(head + ",\"chatKind\":\"dm\",\"chat\":\"c1\",\"msg\":\"m" + i
                        + "\",\"name\":\"Ann\",\"text\":\"line \\\"" + i + "\\\"\\n!\"}"));
            }
            check(last == a && a.count == 8 && a.lines.size() == 5, "one chat, five lines");
            same(a.lines.get(4).text, "line \"6\"\n!", "the newest, unescaped");
            same(a.msg, "m6", "read up to the newest");
            ChatNotices.Chat other = chats.add(ChatNotices.parse(head + ",\"chatKind\":\"group\",\"chat\":\"c1\"}"));
            check(other != a && other.notificationId() != a.notificationId()
                    && other.notificationId() >= ChatNotices.FIRST_ID, "another chat, another notice");
            chats.add(ChatNotices.parse(hidden));
            check(a.lines.isEmpty() && a.name == null, "the choice turned off hides the lines of before");
            for (String bad : new String[] {null, "", "{", "{\"a\":}", "{\"a\":\"b\"} ", "{\"a\":{}}", "{\"a\":\"b\",}"}) {
                check(ChatNotices.parse(bad) == null, "taken: " + bad);
            }
        });
        test("an answer given while the core is down is kept and sent once, in order, after it starts", () -> {
            final String[] kept = {""};
            NoticeQueue queue = new NoticeQueue(new NoticeQueue.Kept() {
                @Override
                public String read() {
                    return kept[0];
                }

                @Override
                public void write(String value) {
                    kept[0] = value;
                }
            });
            final boolean[] up = {false};
            final java.util.List<String> done = new java.util.ArrayList<>();
            final boolean[] refuses = {false};
            NoticeQueue.Core core = new NoticeQueue.Core() {
                @Override
                public boolean running() {
                    return up[0];
                }

                @Override
                public void reply(String kind, String chat, String channel, String thread, String text) throws Exception {
                    if (!up[0] || refuses[0]) {
                        throw new Exception("not done");
                    }
                    done.add("reply " + kind + " " + chat + " " + text);
                }

                @Override
                public void markRead(String kind, String chat, String channel, String msg) throws Exception {
                    if (!up[0]) {
                        throw new Exception("not started");
                    }
                    done.add("read " + chat + " " + msg);
                }
            };
            same(queue.run(new NoticeQueue.Action(true, "dm", "c1", "", "", "a,b\nsecond"), core), NoticeQueue.Done.LATER, "kept");
            same(queue.run(new NoticeQueue.Action(false, "dm", "c1", "", "m9", ""), core), NoticeQueue.Done.LATER, "kept too");
            queue.flush(core);
            check(done.isEmpty() && !kept[0].isEmpty(), "still waits");
            up[0] = true;
            queue.flush(core);
            queue.flush(core);
            same(done, java.util.Arrays.asList("reply dm c1 a,b\nsecond", "read c1 m9"), "once, in order, the text whole");
            refuses[0] = true;
            same(queue.run(new NoticeQueue.Action(true, "dm", "c1", "", "", "no right"), core), NoticeQueue.Done.FAILED, "refused");
            check(kept[0].isEmpty(), "a refusal of a running core is not kept");
            queue.add(new NoticeQueue.Action(true, "dm", "c1", "", "", "waited"));
            same(queue.flush(core).get(0).text, "waited", "a refusal at the flush is told");
            check(kept[0].isEmpty(), "and not repeated at every start");
        });
    }

    // PHONE-SHARE-IN-1: what another app shares with the app
    private static void shareTests() {
        test("a share carries text and addresses of the system's content, and nothing else is taken", () -> {
            ShareIn in = new ShareIn();
            check(!in.offer("android.intent.action.VIEW", "x", Arrays.asList("content://a/1")), "only a share");
            check(!in.offer("android.intent.action.SEND", null, null), "nothing in it");
            check(!in.offer("android.intent.action.SEND", "", Arrays.asList("file:///data/data/org.echofog.android/x")), "a file: address is the app's own ground");
            same(in.summary(), "null", "nothing waits");
            check(in.offer("android.intent.action.SEND_MULTIPLE", "caption \"q\"\n", Arrays.asList("content://a/1", "http://x/2", "content://b/3")), "taken");
            same(in.summary(), "{\"text\":\"caption \\\"q\\\"\\n\",\"files\":2}", "the page is told the text and the count, never an address");
        });

        test("the files of a share come out one by one, once, and drop forgets them", () -> {
            ShareIn in = new ShareIn();
            in.offer("android.intent.action.SEND_MULTIPLE", null, Arrays.asList("content://a/1", "content://a/2"));
            same(in.nextFile(), "content://a/1", "first");
            same(in.summary(), "{\"text\":\"\",\"files\":1}", "one is left");
            same(in.nextFile(), "content://a/2", "second");
            same(in.nextFile(), null, "no more");
            in.offer("android.intent.action.SEND", "t", Arrays.asList("content://a/9"));
            in.drop();
            same(in.nextFile(), null, "dropped");
            same(in.summary(), "null", "dropped");
        });

        test("a share is bounded: count of files, length of text and of an address", () -> {
            ShareIn in = new ShareIn();
            List<String> many = new ArrayList<>();
            for (int i = 0; i < ShareIn.MAX_FILES + 5; i++) {
                many.add("content://a/" + i);
            }
            many.add("content://a/" + "x".repeat(ShareIn.MAX_URI));
            in.offer("android.intent.action.SEND_MULTIPLE", "z".repeat(ShareIn.MAX_TEXT + 100) + "\u0000\u0007", many);
            String summary = in.summary();
            check(summary.contains("\"files\":" + ShareIn.MAX_FILES), "files: " + summary);
            check(summary.length() < ShareIn.MAX_TEXT + 50 && !summary.contains("\u0000"), "text cut, no control characters");
        });

        test("a share of the page is asked of the host like a pick: the page names the chat, the host the file", () -> {
            FakeCore core = new FakeCore();
            Picking host = new Picking();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("5\nSendSharedFile\n[\"abc\"]", out);
            same(host.asked, Arrays.asList("shared contact abc"), "asked the host");
            host.last.file("k1/pic.jpg");
            same(core.calls, Arrays.asList("file_send {\"contact\":\"abc\",\"file\":\"k1/pic.jpg\"}"), "the core");
            bridge.onMessage("6\nSendSharedGroupFile\n[\"g1\",\"\",\"\"]", out);
            host.last.file("k2/clip.mp4");
            same(core.calls.get(1), "file_send {\"group\":\"g1\",\"channel\":\"\",\"thread\":\"\",\"file\":\"k2/clip.mp4\"}", "a space");
            bridge.onMessage("7\nSendSharedFile\n[\"abc\"]", out);
            host.last.none();
            same(out.sent.get(out.sent.size() - 1), "ok\n7\nnull", "no more files");
            bridge.onMessage("8\nSendSharedFile\n[\"a\",\"b\"]", out);
            check(out.sent.get(out.sent.size() - 1).startsWith("err\n8\n"), "read plainly or refused");
            bridge.onMessage("9\nSendSharedFile\n[\"abc\"]", out);
            host.last.file("../x");
            check(out.sent.get(out.sent.size() - 1).startsWith("err\n9\n"), "not a copy of the app");
            new Bridge(core, NOW, url -> {}, NO_HOST).onMessage("10\nSendSharedFile\n[\"abc\"]", out);
            check(out.sent.get(out.sent.size() - 1).startsWith("err\n10\n"), "a host with no dialog");
        });
    }

    private static void choiceTests() {
        // staying connected is opt-in: no service and no permanent notification before a yes
        test("until the user answers there is no consent, and the question is due", () -> {
            Map<String, String> kept = new HashMap<>();
            ConnectionChoice choice = new ConnectionChoice(kept::get, kept::put);
            check(choice.unanswered() && !choice.granted(), "at first");
        });

        test("an answer is kept, asked once and can be changed", () -> {
            Map<String, String> kept = new HashMap<>();
            ConnectionChoice choice = new ConnectionChoice(kept::get, kept::put);
            choice.answer(false);
            check(!choice.unanswered() && !choice.granted(), "not now");
            ConnectionChoice later = new ConnectionChoice(kept::get, kept::put);
            check(!later.unanswered() && !later.granted(), "not now, after a restart");
            later.answer(true);
            check(new ConnectionChoice(kept::get, kept::put).granted(), "yes, kept");
            later.answer(false);
            check(!new ConnectionChoice(kept::get, kept::put).granted(), "withdrawn, kept");
        });

        // PHONE-STAY-AND-CALL-1: the first-run question is shown once; the battery request follows a yes, once
        test("the first-run question is due once, and a refusal is not asked again", () -> {
            Map<String, String> kept = new HashMap<>();
            ConnectionChoice first = new ConnectionChoice(kept::get, kept::put);
            check(first.unanswered(), "due at the first launch");
            first.answer(false);
            check(!new ConnectionChoice(kept::get, kept::put).unanswered(), "not due after a refusal");
            check(!new ConnectionChoice(kept::get, kept::put).batteryDue(false), "no battery request without a yes");
        });

        test("the battery request follows a yes once, and not when the app is exempt", () -> {
            Map<String, String> kept = new HashMap<>();
            ConnectionChoice choice = new ConnectionChoice(kept::get, kept::put);
            choice.answer(true);
            check(!choice.batteryDue(true), "exempt already");
            check(choice.batteryDue(false), "due after a yes");
            choice.batteryAsked();
            check(!new ConnectionChoice(kept::get, kept::put).batteryDue(false), "seen once, not again");
        });

        test("anything else in the store is no consent", () -> {
            for (String odd : new String[] {"", "true", "YES", "1"}) {
                Map<String, String> kept = new HashMap<>();
                kept.put(ConnectionChoice.KEY, odd);
                check(!new ConnectionChoice(kept::get, kept::put).granted(), "granted by " + odd);
            }
        });
    }

    private static final class JobSteps implements FetchRun.Steps {
        final List<String> done = new ArrayList<>();
        boolean window;
        boolean noAccount;
        Exception notStarted;
        RuntimeException fetchCrash;

        @Override
        public boolean accountExists() {
            return !noAccount;
        }

        @Override
        public boolean windowVisible() {
            return window;
        }

        @Override
        public void networkChanged() {
            done.add("network");
        }

        @Override
        public void startCore() {
            done.add("start");
        }

        @Override
        public void awaitCore() throws Exception {
            done.add("await");
            if (notStarted != null) {
                throw notStarted;
            }
        }

        @Override
        public void fetch(int seconds) {
            done.add("fetch " + seconds);
            if (fetchCrash != null) {
                throw fetchCrash;
            }
        }
    }

    private static void jobTests() {
        test("a scheduled run starts the core, waits for it and fetches once", () -> {
            JobSteps steps = new JobSteps();
            same(FetchRun.run(steps), "fetched", "outcome");
            // without the service nobody told the core of a change of network: the job does
            same(steps.done, Arrays.asList("start", "await", "network", "fetch " + FetchRun.FETCH_SECONDS), "steps");
        });

        // a foreground service does not keep the processor awake: the job fetches beside it too
        test("while the window is shown there is nothing to do", () -> {
            JobSteps steps = new JobSteps();
            steps.window = true;
            same(FetchRun.run(steps), "skipped", "outcome");
            same(steps.done, new ArrayList<String>(), "steps");
        });

        // the account is made on the app's own screens: a job must not make one, or start the core
        test("before there is an account a run does nothing", () -> {
            JobSteps steps = new JobSteps();
            steps.noAccount = true;
            same(FetchRun.run(steps), "no account", "outcome");
            same(steps.done, new ArrayList<String>(), "steps");
        });

        test("a core that does not start, or a crash of the fetch, ends the run and not the app", () -> {
            JobSteps steps = new JobSteps();
            steps.notStarted = new Exception("the core did not start in time");
            same(FetchRun.run(steps), "failed: Exception", "outcome");
            same(steps.done, Arrays.asList("start", "await"), "no fetch without a core");
            JobSteps crash = new JobSteps();
            crash.fetchCrash = new IllegalStateException("secret detail");
            same(FetchRun.run(crash), "failed: IllegalStateException", "outcome without the text");
        });

        test("the period is within what the system allows", () ->
                check(FetchRun.PERIOD_MS >= TimeUnit.MINUTES.toMillis(15), "less than 15 minutes"));
    }

    private static void backTests() {
        test("back asks the page and stays while it closed something", () -> {
            List<String> asked = new ArrayList<>();
            int[] left = new int[1];
            Back.press((script, answer) -> {
                asked.add(script);
                answer.got("true");
            }, () -> left[0]++);
            same(asked, Collections.singletonList(Back.ASK), "the question");
            same(left[0], 0, "left the app");
        });
        test("back leaves when the page has nothing to close or no page", () -> {
            for (String value : new String[] {"false", "null", "", null}) {
                int[] left = new int[1];
                Back.press((script, answer) -> answer.got(value), () -> left[0]++);
                same(left[0], 1, "answer " + value);
            }
            int[] left = new int[1];
            Back.press(null, () -> left[0]++);
            same(left[0], 1, "no page");
        });
    }

    // E19-CALL-HOST-1: the microphone, the foreground service and the audio route are held for one call.
    private static final class FakePhone implements CallGate.Phone {
        final List<String> did = new ArrayList<>();
        boolean visible = true;
        boolean allowed = true;
        boolean refuseService;
        boolean cameraOk = true;
        boolean refuseCameraService;

        @Override
        public boolean cameraAllowed() {
            return cameraOk;
        }

        @Override
        public void askCamera() {
            did.add("ask camera");
        }

        @Override
        public void cameraService(boolean on) {
            if (on && refuseCameraService) {
                throw new IllegalStateException("not from the background");
            }
            did.add(on ? "camera+" : "camera-");
        }

        @Override
        public boolean windowVisible() {
            return visible;
        }

        @Override
        public boolean micAllowed() {
            return allowed;
        }

        @Override
        public void askMic() {
            did.add("ask");
        }

        int ticket;

        @Override
        public void askUser(int asked, String invite) {
            ticket = asked;
            did.add(invite == null ? "confirm" : "confirm " + invite);
        }

        @Override
        public void tellPage(String event) {
            did.add("page " + event);
        }

        @Override
        public void startService() {
            if (refuseService) {
                throw new IllegalStateException("not from the background");
            }
            did.add("service+");
        }

        @Override
        public void stopService() {
            did.add("service-");
        }

        @Override
        public void audio(boolean call) {
            did.add(call ? "audio+" : "audio-");
        }

        @Override
        public void keepCore(boolean call) {
            did.add(call ? "core+" : "core-");
        }

        @Override
        public void leaveCore() {
            did.add("leave");
        }

        @Override
        public void dropPage() {
            did.add("drop");
        }

        @Override
        public void checkRoom() {
            did.add("room?");
        }

        String take() {
            String all = String.join(" ", did);
            did.clear();
            return all;
        }
    }

    private static final class Waited implements CallGate.Waiter, CallGate.Grant {
        final List<String> got = new ArrayList<>();

        @Override
        public void ok() {
            got.add("ok");
        }

        @Override
        public void no(CallGate.Refusal why) {
            got.add("no " + why);
        }

        @Override
        public void grant(String[] resources) {
            got.add("grant " + String.join(",", resources));
        }

        @Override
        public void deny() {
            got.add("deny");
        }
    }

    private static final String AUDIO = "android.webkit.resource.AUDIO_CAPTURE";
    private static final String VIDEO = "android.webkit.resource.VIDEO_CAPTURE";
    private static final String OWN = "https://app.echofog.invalid/";

    private static final class Calling {
        final FakePhone phone = new FakePhone();
        final Clockwork clock = new Clockwork();
        final CallGate gate = new CallGate(phone, clock);

        /** The user's yes, as the host's dialog or the ring gives it. */
        Calling said() {
            gate.consent(null);
            return this;
        }

        /** A call that runs: the page opened the microphone and the core joined. */
        Calling inCall() {
            said();
            gate.microphone(OWN, new String[] {AUDIO}, new Waited());
            gate.serviceStarted();
            gate.join("c", new Waited());
            gate.joined(true);
            phone.take();
            return this;
        }
    }

    private static final class FakeBell implements Ringer.Bell {
        final List<String> did = new ArrayList<>();

        @Override
        public void show(Ringer.Ring ring) {
            did.add("show " + ring.name);
        }

        @Override
        public void hide() {
            did.add("hide");
        }

        @Override
        public void tellPage() {
            did.add("page");
        }

        String take() {
            String all = String.join(" ", did);
            did.clear();
            return all;
        }
    }

    private static final class Ringing {
        final FakeBell bell = new FakeBell();
        final Calling calls = new Calling();
        final Clockwork clock = new Clockwork();
        final Ringer ringer = new Ringer(bell, calls.gate, clock);
    }

    // PHONE-VIDEO-CALL-1: the camera of a call
    private static void cameraTests() {
        test("the camera goes to the app's own page, alone, and only in a call", () -> {
            for (String origin : new String[] {"https://evil.example/", "http://app.echofog.invalid/", "", null}) {
                Calling c = new Calling().inCall();
                Waited w = new Waited();
                c.gate.camera(origin, new String[] {VIDEO}, w);
                same(w.got, Arrays.asList("deny"), "origin " + origin);
                same(c.phone.take(), "", "what " + origin + " started");
            }
            for (String[] odd : new String[][] {{AUDIO}, {VIDEO, AUDIO}, {}, {"android.webkit.resource.PROTECTED_MEDIA_ID"}}) {
                Calling c = new Calling().inCall();
                Waited w = new Waited();
                c.gate.camera(OWN, odd, w);
                same(w.got, Arrays.asList("deny"), "resources " + Arrays.toString(odd));
            }
            Calling idle = new Calling();
            Waited w = new Waited();
            idle.gate.camera(OWN, new String[] {VIDEO}, w);
            same(w.got, Arrays.asList("deny"), "no call");
            same(idle.phone.take(), "", "nothing started outside a call");
        });

        test("a camera is given from a window in front, with the service of the call made a camera service", () -> {
            Calling c = new Calling().inCall();
            Waited w = new Waited();
            c.gate.camera(OWN, new String[] {VIDEO}, w);
            same(w.got, Arrays.asList("grant " + VIDEO), "the camera and nothing else");
            same(c.phone.take(), "camera+", "the service");

            Calling hidden = new Calling().inCall();
            hidden.phone.visible = false;
            Waited h = new Waited();
            hidden.gate.camera(OWN, new String[] {VIDEO}, h);
            same(h.got, Arrays.asList("deny"), "a window behind others");
            same(hidden.phone.take(), "page " + CallGate.CAMERA_OFF, "the page is told");

            Calling late = new Calling().inCall();
            late.phone.refuseCameraService = true;
            Waited l = new Waited();
            late.gate.camera(OWN, new String[] {VIDEO}, l);
            same(l.got, Arrays.asList("deny"), "the system refused the camera service");
        });

        test("without the permission the user is asked once; a no tells the page, a yes gives the camera", () -> {
            Calling c = new Calling().inCall();
            c.phone.cameraOk = false;
            Waited w = new Waited();
            c.gate.camera(OWN, new String[] {VIDEO}, w);
            same(c.phone.take(), "ask camera", "the system's question");
            same(w.got, Arrays.asList(), "waits");
            c.gate.cameraAnswered(); // still no
            same(w.got, Arrays.asList("deny"), "refused");
            same(c.phone.take(), "page " + CallGate.CAMERA_DENIED, "the page is told, to say what to do");

            Calling yes = new Calling().inCall();
            yes.phone.cameraOk = false;
            Waited y = new Waited();
            yes.gate.camera(OWN, new String[] {VIDEO}, y);
            yes.phone.take();
            yes.phone.cameraOk = true;
            yes.gate.cameraAnswered();
            same(y.got, Arrays.asList("grant " + VIDEO), "allowed");
            same(yes.phone.take(), "camera+", "the service");
            yes.gate.cameraAnswered(); // a late repeat changes nothing
            same(y.got.size(), 1, "once");
        });

        test("a window that goes behind others puts the camera out; the call stays", () -> {
            Calling c = new Calling().inCall();
            c.gate.camera(OWN, new String[] {VIDEO}, new Waited());
            c.phone.take();
            c.gate.windowHidden();
            same(c.phone.take(), "page " + CallGate.CAMERA_OFF + " camera-", "the page stops it, the service is the microphone's again");
            check(c.gate.inCall(), "the call goes on");
            c.gate.windowHidden();
            same(c.phone.take(), "", "once");

            Calling none = new Calling().inCall();
            none.gate.windowHidden();
            same(none.phone.take(), "", "no camera, nothing to do");
        });

        test("the end of a call ends the camera: the next call asks again", () -> {
            Calling c = new Calling().inCall();
            c.gate.camera(OWN, new String[] {VIDEO}, new Waited());
            c.gate.left();
            c.phone.take();
            c.gate.windowHidden();
            same(c.phone.take(), "", "no camera is left to put out");
        });
    }

    private static void callTests() {
        test("the microphone goes to the app's own page only, and nothing but the microphone", () -> {
            for (String origin : new String[] {"https://evil.example/", "http://app.echofog.invalid/",
                    "https://app.echofog.invalid.evil.example/", "https://app.echofog.invalid:8443/",
                    "https://user@app.echofog.invalid/", "", null}) {
                Calling c = new Calling();
                Waited w = new Waited();
                c.gate.microphone(origin, new String[] {AUDIO}, w);
                same(w.got, Arrays.asList("deny"), "origin " + origin);
                same(c.phone.take(), "", "what " + origin + " started");
            }
            for (String[] asked : new String[][] {{VIDEO}, {"android.webkit.resource.PROTECTED_MEDIA_ID"}, {}}) {
                Calling c = new Calling();
                Waited w = new Waited();
                c.gate.microphone(OWN, asked, w);
                same(w.got, Arrays.asList("deny"), Arrays.toString(asked));
                same(c.phone.take(), "", "started");
            }
            Calling c = new Calling().said();
            Waited w = new Waited();
            c.gate.microphone(OWN, new String[] {VIDEO, AUDIO}, w);
            c.gate.serviceStarted();
            same(w.got, Arrays.asList("grant " + AUDIO), "camera and microphone");
        });

        test("the microphone is given once the service of the call runs", () -> {
            Calling c = new Calling().said();
            Waited w = new Waited();
            c.gate.microphone(OWN, new String[] {AUDIO}, w);
            same(c.phone.take(), "core+ service+", "at the request");
            same(w.got, new ArrayList<String>(), "before the service runs");
            check(c.gate.serviceStarted(), "the service is not wanted");
            same(c.phone.take(), "audio+", "once it runs");
            same(w.got, Arrays.asList("grant " + AUDIO), "answer");
        });

        test("the microphone permission is asked at the call; a no means no call", () -> {
            Calling c = new Calling().said();
            c.phone.allowed = false;
            Waited mic = new Waited();
            c.gate.microphone(OWN, new String[] {AUDIO}, mic);
            same(c.phone.take(), "ask", "the question");
            c.gate.micAnswered();
            same(mic.got, Arrays.asList("deny"), "the page's microphone");
            Waited join = new Waited();
            c.gate.join("c", join); // the page goes on without a microphone
            same(join.got, Arrays.asList("no NO_MIC"), "the join");
            same(c.phone.take(), "", "no second question, no service");
            check(!c.gate.inCall(), "a call holds on");
            c.said().gate.join("c", new Waited());
            same(c.phone.take(), "ask", "the next attempt asks again");
        });

        test("a yes to the question starts the call", () -> {
            Calling c = new Calling().said();
            c.phone.allowed = false;
            Waited join = new Waited();
            c.gate.join("c", join);
            c.phone.allowed = true;
            c.gate.micAnswered();
            c.gate.serviceStarted();
            same(c.phone.take(), "ask core+ service+ audio+", "what happened");
            same(join.got, Arrays.asList("ok"), "the join");
        });

        test("a hidden window starts no call", () -> {
            Calling c = new Calling();
            c.phone.visible = false;
            Waited join = new Waited();
            c.gate.join("c", join);
            same(join.got, Arrays.asList("no HIDDEN"), "the join");
            same(c.phone.take(), "", "started");
        });

        test("a service the system refuses means no call and nothing held", () -> {
            Calling c = new Calling().said();
            c.phone.refuseService = true;
            Waited join = new Waited();
            c.gate.join("c", join);
            same(join.got, Arrays.asList("no SERVICE"), "refused at once");
            same(c.phone.take(), "core+ core-", "held");
            c.phone.refuseService = false;
            c.said();
            Waited again = new Waited();
            c.gate.join("c", again);
            c.gate.serviceFailed();
            same(again.got, Arrays.asList("no SERVICE"), "refused in the service");
            same(c.phone.take(), "core+ service+ core-", "held");
        });

        test("the end of the call ends the service, the route and the core's call state", () -> {
            Calling c = new Calling().inCall();
            c.gate.left();
            same(c.phone.take(), "audio- service- core-", "at the end");
            check(!c.gate.inCall(), "a call holds on");
            c.clock.pass();
            same(c.phone.take(), "", "afterwards");
            check(!c.gate.serviceStarted(), "a late service is wanted");
        });

        test("a call left before its service ran leaves no service behind", () -> {
            Calling c = new Calling().said();
            Waited join = new Waited();
            c.gate.join("c", join);
            c.gate.left();
            same(join.got, Arrays.asList("no SERVICE"), "the join");
            // stopping a service that has not shown its notification yet would crash the app
            same(c.phone.take(), "core+ service+ core-", "held");
            check(!c.gate.serviceStarted(), "the service is told to stop itself");
        });

        test("a join the core refuses ends what was started; a refused second join ends nothing", () -> {
            Calling c = new Calling().said();
            c.gate.join("c", new Waited());
            c.gate.serviceStarted();
            c.phone.take();
            c.gate.joined(false);
            same(c.phone.take(), "audio- service- core-", "the first join failed");
            c = new Calling().inCall();
            Waited second = new Waited();
            c.gate.join("c", second);
            c.gate.joined(false);
            same(second.got, Arrays.asList("ok"), "the second join reaches the core");
            check(c.gate.inCall(), "the running call ended");
            same(c.phone.take(), "", "touched");
        });

        test("a join that comes through after the call ended is left again", () -> {
            Calling c = new Calling().said();
            c.gate.join("c", new Waited());
            c.gate.serviceStarted();
            c.gate.left();
            c.phone.take();
            c.gate.joined(true);
            same(c.phone.take(), "leave", "what happened");
        });

        test("a microphone that no join follows is taken back", () -> {
            Calling c = new Calling().said();
            c.gate.microphone(OWN, new String[] {AUDIO}, new Waited());
            c.gate.serviceStarted();
            c.phone.take();
            same(c.clock.lastDelay, CallGate.JOIN_WAIT_MS, "the wait");
            c.clock.pass();
            same(c.phone.take(), "audio- service- core- leave drop", "after it");
        });

        test("a page that is gone ends its call, in the core too", () -> {
            Calling c = new Calling().inCall();
            c.gate.pageGone();
            same(c.phone.take(), "audio- service- core- leave", "what happened");
            c.gate.pageGone();
            same(c.phone.take(), "", "without a call");
        });

        test("a service the system ends takes the call with it", () -> {
            Calling c = new Calling().inCall();
            c.gate.serviceGone();
            same(c.phone.take(), "audio- service- core- leave drop", "what happened");
        });

        test("a media link that stays down ends the call; one that comes back does not", () -> {
            Calling c = new Calling().inCall();
            c.gate.event(LINK_DOWN);
            same(c.clock.due.size(), 2, "the look at the room and the wait for the link");
            c.gate.event(LINK_UP);
            c.clock.pass();
            check(c.gate.inCall(), "a link that came back ended the call");
            c.phone.take();
            c.gate.event(LINK_DOWN);
            c.gate.event(LINK_DOWN);
            c.clock.pass();
            check(!c.gate.inCall(), "the call outlived its bridge");
            check(c.phone.take().endsWith("audio- service- core- leave drop"), "what happened");
        });

        test("a call the core no longer holds ends on the phone", () -> {
            Calling c = new Calling().inCall();
            c.clock.pass();
            same(c.phone.take(), "room?", "the look");
            c.clock.pass();
            same(c.phone.take(), "room?", "again");
            c.gate.roomGone();
            same(c.phone.take(), "audio- service- core- drop", "gone");
            c.clock.pass();
            same(c.phone.take(), "", "afterwards");
        });

        test("the page's join waits for the host, and its leaving is told", () -> {
            List<String> told = new ArrayList<>();
            Bridge.Confirmation[] asked = new Bridge.Confirmation[1];
            Bridge.Host host = new Bridge.Host() {
                @Override
                public void request(String name, Bridge.Reply reply) {
                    told.add(name);
                    reply.ok("true");
                }

                @Override
                public void callJoin(String callId, Bridge.Confirmation answer) {
                    told.add("join " + callId);
                    asked[0] = answer;
                }

                @Override
                public void callJoined(boolean ok) {
                    told.add("joined " + ok);
                }

                @Override
                public void callLeft() {
                    told.add("left");
                }
            };
            FakeCore core = new FakeCore();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("1\nJoinRoom\n[\"c\",\"d\"]", out);
            same(core.calls, new ArrayList<String>(), "before the host's yes");
            asked[0].yes();
            core.fail = new Exception("no");
            bridge.onMessage("2\nJoinRoom\n[\"c\",\"d\"]", out);
            asked[0].yes();
            bridge.onMessage("3\nJoinRoom\n[\"c\",\"d\"]", out);
            asked[0].no("no microphone");
            core.fail = null;
            bridge.onMessage("4\nLeaveRoom\n[]", out);
            bridge.onMessage("host\n5\ncall.speaker", out);
            bridge.onMessage("host\n6\ncall.earpiece", out);
            same(told, Arrays.asList("join c", "joined true", "join c", "joined false", "join c", "left",
                    "call.speaker", "call.earpiece"), "told");
            same(core.calls, Arrays.asList("JoinRoom [\"c\",\"d\"]", "JoinRoom [\"c\",\"d\"]", "LeaveRoom []"), "calls");
            same(out.sent.get(2), "err\n3\nno microphone", "the refusal");
            Out bare = new Out();
            new Bridge(new FakeCore(), NOW, url -> {}, NO_HOST).onMessage("1\nJoinRoom\n[\"c\",\"d\"]", bare);
            check(bare.sent.get(0).startsWith("err\n1\n"), "a host without calls let a join through");
        });

        test("the core stays in the foreground while a call runs behind a hidden window", () -> {
            Clockwork c = new Clockwork();
            CoreState state = new CoreState(c, c);
            state.window(true);
            state.coreStarted("foreground");
            state.call(true);
            state.window(false);
            c.pass();
            same(c.applied, new ArrayList<String>(), "during the call");
            state.call(false);
            c.pass();
            same(c.applied, Arrays.asList("suspended"), "after it");
        });

        test("a headset comes before the earpiece, and the speaker only when asked for", () -> {
            List<AudioRoute.Kind> all = Arrays.asList(AudioRoute.Kind.SPEAKER, AudioRoute.Kind.EARPIECE,
                    AudioRoute.Kind.WIRED, AudioRoute.Kind.BLUETOOTH);
            same(AudioRoute.pick(all, false), AudioRoute.Kind.BLUETOOTH, "everything");
            same(AudioRoute.pick(all, true), AudioRoute.Kind.SPEAKER, "the speaker is asked for");
            same(AudioRoute.pick(all.subList(0, 3), false), AudioRoute.Kind.WIRED, "no Bluetooth");
            same(AudioRoute.pick(all.subList(0, 2), false), AudioRoute.Kind.EARPIECE, "no headset");
            same(AudioRoute.pick(all.subList(0, 1), false), AudioRoute.Kind.SPEAKER, "a tablet");
            same(AudioRoute.pick(new ArrayList<AudioRoute.Kind>(), false), null, "nothing");
        });

        test("a script of the page starts no call without the user's yes in the host", () -> {
            Calling c = new Calling();
            Waited mic = new Waited();
            c.gate.microphone(OWN, new String[] {AUDIO}, mic);
            same(c.phone.take(), "confirm", "the host asks");
            same(mic.got, new ArrayList<String>(), "before the answer");
            c.gate.userAnswered(c.phone.ticket, false);
            same(mic.got, Arrays.asList("deny"), "the microphone after a no");
            same(c.phone.take(), "", "started");
            Waited join = new Waited();
            c.gate.join("c", join); // the page goes on without a microphone
            same(join.got, Arrays.asList("no DECLINED"), "the join");
            same(c.phone.take(), "", "asked twice");
            check(!c.gate.inCall(), "a call holds on");
            Waited direct = new Waited();
            c.gate.join("c", direct); // a join alone asks too
            same(c.phone.take(), "confirm", "the question");
            same(direct.got, new ArrayList<String>(), "before the answer");
            c.gate.userAnswered(c.phone.ticket, true);
            c.gate.serviceStarted();
            same(direct.got, Arrays.asList("ok"), "after the yes");
        });

        test("an answer to an old question starts nothing", () -> {
            Calling c = new Calling();
            c.gate.join("c", new Waited());
            int old = c.phone.ticket;
            c.gate.pageGone();
            Waited join = new Waited();
            c.gate.join("d", join);
            c.phone.take();
            c.gate.userAnswered(old, true);
            same(join.got, new ArrayList<String>(), "the new question");
            same(c.phone.take(), "", "started");
        });

        test("the yes to one call is not a yes to another, nor does it last", () -> {
            Calling c = new Calling();
            c.gate.consent("c");
            Waited other = new Waited();
            c.gate.join("d", other);
            same(c.phone.take(), "confirm", "another call is asked about");
            c.gate.pageGone();
            c.gate.consent("c");
            c.gate.microphone(OWN, new String[] {AUDIO}, new Waited());
            c.gate.serviceStarted();
            c.phone.take();
            Waited swapped = new Waited();
            c.gate.join("d", swapped);
            same(swapped.got, Arrays.asList("no DECLINED"), "a join of another room");
            check(!c.gate.inCall(), "the microphone stays after it");
            Calling late = new Calling();
            late.gate.consent(null);
            late.clock.pass();
            late.gate.join("c", new Waited());
            same(late.phone.take(), "confirm", "a yes of a minute ago");
        });

        // 859: the host reads the call out of the page's arguments; what it cannot read may be any call
        test("a join or an invitation the host cannot read reaches neither a question nor the core", () -> {
            List<String> told = new ArrayList<>();
            Bridge.Host host = new Bridge.Host() {
                @Override
                public void request(String name, Bridge.Reply reply) {}

                @Override
                public void callJoin(String callId, Bridge.Confirmation answer) {
                    told.add("join " + callId);
                }

                @Override
                public void callInvite(String args, Bridge.Confirmation answer) {
                    told.add("invite " + args);
                }
            };
            FakeCore core = new FakeCore();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            List<String> bad = new ArrayList<>();
            for (String args : new String[] {"[\"\\u0063\",\"d\"]", "[\"c\",\"\\u0064\"]", "[\"c\"]",
                    "[\"c\",\"d\",\"e\"]", "[1,\"d\"]", "[null,\"d\"]", "[]", "[\"c\",\"d\",]"}) {
                bad.add("JoinRoom\n" + args);
            }
            for (String args : new String[] {"[\"\\u006bey\"]", "[\"key\",\"x\"]", "[1]", "[null]", "[]", "[\"\"]"}) {
                bad.add("InviteToCall\n" + args);
            }
            for (String call : bad) {
                Out out = new Out();
                bridge.onMessage("1\n" + call, out);
                check(out.sent.size() == 1 && out.sent.get(0).startsWith("err\n1\n"), "not refused: " + call);
            }
            same(told, new ArrayList<String>(), "asked");
            same(core.calls, new ArrayList<String>(), "the core");
            bridge.onMessage("2\nJoinRoom\n [ \"c\" , \"d\" ] ", new Out());
            bridge.onMessage("3\nInviteToCall\n[ \"key\" ]", new Out());
            same(told, Arrays.asList("join c", "invite [ \"key\" ]"), "what can be read");
        });

        test("a join of no named call spends no yes", () -> {
            Calling c = new Calling();
            c.gate.consent("c");
            Waited unread = new Waited();
            c.gate.join(null, unread);
            same(unread.got, Arrays.asList("no DECLINED"), "the join");
            same(c.phone.take(), "", "nothing starts, nothing is asked");
            c.gate.join("c", new Waited());
            check(!c.phone.take().contains("confirm"), "the yes did not wait for its call");
        });

        test("a yes counts for one call", () -> {
            Calling c = new Calling().inCall();
            c.gate.left();
            c.phone.take();
            c.gate.join("c", new Waited());
            same(c.phone.take(), "confirm", "the next call is asked about");
        });

        test("calling somebody is asked about before the invitation leaves, and covers that call only", () -> {
            Calling c = new Calling();
            Waited invite = new Waited();
            c.gate.invite("[\"key\"]", invite);
            same(c.phone.take(), "confirm [\"key\"]", "the question");
            same(invite.got, new ArrayList<String>(), "before the answer");
            c.gate.userAnswered(c.phone.ticket, true);
            same(invite.got, Arrays.asList("ok"), "after the yes");
            Waited early = new Waited();
            c.gate.join("d", early); // a script joins elsewhere while the invitation is on its way
            same(c.phone.take(), "confirm", "the yes is not for any room");
            c.gate.pageGone();
            c.gate.invite("[\"key\"]", new Waited());
            c.gate.userAnswered(c.phone.ticket, true);
            c.phone.take();
            c.gate.invited("c");
            c.gate.microphone(OWN, new String[] {AUDIO}, new Waited());
            same(c.phone.take(), "core+ service+", "no second question");
            c.gate.serviceStarted();
            Waited join = new Waited();
            c.gate.join("c", join);
            same(join.got, Arrays.asList("ok"), "the join of that call");
            Calling no = new Calling();
            Waited refused = new Waited();
            no.gate.invite("[\"key\"]", refused);
            no.gate.userAnswered(no.phone.ticket, false);
            same(refused.got, Arrays.asList("no DECLINED"), "after a no");
            Calling failed = new Calling();
            failed.gate.invite("[\"key\"]", new Waited());
            failed.gate.userAnswered(failed.phone.ticket, true);
            failed.gate.invited(null);
            failed.phone.take();
            failed.gate.join("c", new Waited());
            same(failed.phone.take(), "confirm", "a yes to an invitation that did not leave");
        });

        test("hanging up from the notification ends the call", () -> {
            Calling c = new Calling().inCall();
            check(!c.gate.action(null) && !c.gate.action("android.intent.action.MAIN"), "another action");
            check(c.gate.inCall(), "ended by another action");
            check(c.gate.action(CallGate.HANGUP), "the action is not taken");
            check(!c.gate.inCall(), "the call goes on");
            same(c.phone.take(), "page " + CallGate.PAGE_HANGUP + " audio- service- core- leave", "what happened");
            c.clock.pass();
            same(c.phone.take(), "drop", "a page that did not leave");
            Calling left = new Calling().inCall();
            left.gate.hangUp();
            left.gate.left();
            left.phone.take();
            left.clock.pass();
            same(left.phone.take(), "", "a page that left");
        });

        test("a contact rings with its name, never with an identifier", () -> {
            same(Ringer.name("Аня", "ab12cd34ef56"), "Аня", "a name");
            for (String none : new String[] {null, "", "  ", "ab12cd34ef56", "AB12CD34EF56AB12", "ab12cd34ef56…",
                    "ab12cd34ef56..."}) {
                same(Ringer.name(none, "ab12cd34ef56"), null, "shown for " + none);
            }
            same(Ringer.name("ab12", "ab12"), null, "the identifier itself");
            Ringing r = new Ringing();
            r.ringer.incoming("c", "k", "ab12cd34ef56", "");
            same(r.bell.take(), "show null", "a contact without a name");
        });

        test("an accepted ring is the user's yes to that call, told to the page once", () -> {
            Ringing r = new Ringing();
            r.ringer.incoming("c", "k", "f", "Аня");
            same(r.bell.take(), "show Аня", "it rings");
            same(r.calls.phone.take(), "", "ringing starts nothing");
            check(!r.ringer.accept("d"), "another call accepted");
            check(r.ringer.taken() == null, "told before the yes");
            check(r.ringer.accept("c"), "not accepted");
            same(r.bell.take(), "hide page", "after the yes");
            Ringer.Ring told = r.ringer.taken();
            check(told != null && "c".equals(told.callId) && "k".equals(told.coordinator) && "f".equals(told.from)
                    && "Аня".equals(told.name), "the ring told");
            check(r.ringer.taken() == null, "told twice");
            r.calls.gate.microphone(OWN, new String[] {AUDIO}, new Waited());
            same(r.calls.phone.take(), "core+ service+", "no second question");
        });

        test("a ring that is declined or left alone gives no yes", () -> {
            Ringing r = new Ringing();
            r.ringer.incoming("c", "k", "f", "Аня");
            r.ringer.decline("c");
            same(r.bell.take(), "show Аня hide", "declined");
            check(!r.ringer.accept("c"), "accepted after the no");
            r.calls.gate.join("c", new Waited());
            same(r.calls.phone.take(), "confirm", "a join after the no");
            Ringing old = new Ringing();
            old.ringer.incoming("c", "k", "f", "Аня");
            old.clock.pass();
            same(old.bell.take(), "show Аня hide", "nobody answered");
            check(!old.ringer.accept("c"), "accepted after it stopped");
            Ringing late = new Ringing();
            late.ringer.incoming("c", "k", "f", "Аня");
            late.ringer.accept("c");
            late.clock.pass();
            check(late.ringer.taken() == null, "a ring a page asks for a minute later");
        });

        test("a phone in a call or ringing already does not ring over it", () -> {
            Ringing r = new Ringing();
            r.ringer.incoming("c", "k", "f", "Аня");
            r.ringer.incoming("c", "k", "f", "Аня");
            r.ringer.incoming("d", "k", "g", "Боб");
            same(r.bell.take(), "show Аня", "one ring");
            Ringing busy = new Ringing();
            busy.calls.inCall();
            busy.ringer.incoming("d", "k", "g", "Боб");
            same(busy.bell.take(), "", "during a call");
        });

        test("the invitation and the join go through the host", () -> {
            List<String> told = new ArrayList<>();
            Bridge.Confirmation[] asked = new Bridge.Confirmation[1];
            Bridge.Host host = new Bridge.Host() {
                @Override
                public void request(String name, Bridge.Reply reply) {
                    told.add(name);
                    reply.ok("true");
                }

                @Override
                public void callInvite(String args, Bridge.Confirmation answer) {
                    told.add("invite " + args);
                    asked[0] = answer;
                }

                @Override
                public void callInvited(String callId) {
                    told.add("invited " + callId);
                }
            };
            FakeCore core = new FakeCore();
            core.result = "{\"callId\":\"abc\",\"coordinator\":\"k\",\"messageId\":\"m\",\"state\":\"sent\"}";
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("1\nInviteToCall\n[\"key\"]", out);
            same(core.calls, new ArrayList<String>(), "before the host's yes");
            asked[0].yes();
            core.fail = new Exception("no");
            bridge.onMessage("2\nInviteToCall\n[\"key\"]", out);
            asked[0].yes();
            same(told, Arrays.asList("invite [\"key\"]", "invited abc", "invite [\"key\"]", "invited null"), "told");
            for (String request : new String[] {"call.accepted", "call.route", "call.speaker", "call.earpiece"}) {
                bridge.onMessage("host\n7\n" + request, out);
            }
            same(told.subList(4, told.size()), Arrays.asList("call.accepted", "call.route", "call.speaker",
                    "call.earpiece"), "the requests of the call screen");
            same(Bridge.firstString("[\"c1\",\"d\"]"), "c1", "the call of a join");
            same(Bridge.firstString(" [ \"c1\" ] "), "c1", "with spaces");
            same(Bridge.firstString("[1]"), null, "not a string");
            same(Bridge.firstString("[\"a\\\"b\"]"), null, "an escape");
            Out bare = new Out();
            new Bridge(new FakeCore(), NOW, url -> {}, NO_HOST).onMessage("1\nInviteToCall\n[\"k\"]", bare);
            check(bare.sent.get(0).startsWith("err\n1\n"), "a host without calls let an invitation through");
        });
    }

    // the events of mobile/calls.go as the binding writes them
    private static final String LINK_DOWN =
            "{\"data\":{\"up\":false},\"event\":\"call:media_link\",\"kind\":\"call.link\",\"source\":\"call\"}";
    private static final String LINK_UP =
            "{\"data\":{\"up\":true},\"event\":\"call:media_link\",\"kind\":\"call.link\",\"source\":\"call\"}";

    // E19-PHONE-FILES-1b: the file the user chose is copied into the outbox of the app, and only that copy is named
    private static final class Picking implements Bridge.Host {
        final List<String> asked = new ArrayList<>();
        Bridge.Pick last;

        @Override
        public void request(String name, Bridge.Reply reply) {}

        @Override
        public void pickFile(boolean group, String id, Bridge.Pick pick) {
            asked.add((group ? "group " : "contact ") + id);
            last = pick;
        }

        @Override
        public void pickShared(boolean group, String id, Bridge.Pick pick) {
            asked.add("shared " + (group ? "group " : "contact ") + id);
            last = pick;
        }

        @Override
        public void saveFile(String id, Bridge.Pick pick) {
            asked.add("save " + id);
            last = pick;
        }

        @Override
        public void saveExport(String kind, Bridge.Pick pick) {
            asked.add("export " + kind);
            last = pick;
        }

        Bridge.PickMany many;
        Bridge.Confirmation confirmation;
        String saved;

        @Override
        public void pickFiles(boolean group, String id, Bridge.PickMany pick) {
            asked.add((group ? "many group " : "many contact ") + id);
            many = pick;
        }

        @Override
        public void confirmAlbum(boolean group, String id, int count, Bridge.Confirmation answer) {
            asked.add("album " + (group ? "group " : "contact ") + id + " " + count);
            confirmation = answer;
        }

        @Override
        public void saveText(String name, String text, Bridge.Pick pick) {
            asked.add("text " + name);
            saved = text;
            last = pick;
        }

        @Override
        public void saveAccount(String passwordLiteral, Bridge.Pick pick) {
            asked.add("account " + passwordLiteral);
            last = pick;
        }

        @Override
        public void pickAccount(Bridge.Pick pick) {
            asked.add("account pick");
            last = pick;
        }
    }

    private static String[] left(File dir) {
        String[] names = dir.list();
        return names == null ? new String[0] : names;
    }

    private static void fileTests() {
        test("a file is copied into a folder of the outbox under a clean name", () -> {
            File outbox = Files.createTempDirectory("outbox").toFile();
            String rel = OutboxCopy.copy(outbox, "../../etc/pass\"wd.txt", new ByteArrayInputStream("hello".getBytes(StandardCharsets.UTF_8)), 100);
            check(rel != null && rel.matches("[A-Za-z0-9_-]{1,64}/[^/\\\"\\x00-\\x1f]{1,200}"), "the name of the copy " + rel);
            File copy = new File(outbox, rel);
            same(new String(Files.readAllBytes(copy.toPath()), StandardCharsets.UTF_8), "hello", "the copy");
            check(copy.getCanonicalPath().startsWith(outbox.getCanonicalPath() + File.separator), "inside the outbox");
            check(rel.endsWith("wd.txt") && !rel.contains("etc"), "the folders of the name are gone: " + rel);
            for (String bad : new String[] {"", ".", "..", "///", "\\", "  "}) {
                String r = OutboxCopy.copy(outbox, bad, new ByteArrayInputStream(new byte[1]), 100);
                check(r != null && r.matches("[A-Za-z0-9_-]+/[^/]+") && !r.endsWith("/.") && !r.endsWith("/.."), "name '" + bad + "' gave " + r);
            }
        });

        test("a file over the limit, or one that breaks off, leaves nothing", () -> {
            File outbox = Files.createTempDirectory("outbox").toFile();
            try {
                OutboxCopy.copy(outbox, "big.bin", new ByteArrayInputStream(new byte[300]), 200);
                check(false, "a file over the limit was copied");
            } catch (OutboxCopy.TooBig e) {
                // expected
            }
            same(left(outbox).length, 0, "left after a file that was too large");
            InputStream broken = new InputStream() {
                int n;

                @Override
                public int read() throws IOException {
                    if (n++ > 10) {
                        throw new IOException("the provider went away");
                    }
                    return 1;
                }
            };
            try {
                OutboxCopy.copy(outbox, "x.bin", broken, 200);
                check(false, "a broken stream was copied");
            } catch (IOException e) {
                // expected
            }
            same(left(outbox).length, 0, "left after a broken stream");
            String rel = OutboxCopy.copy(outbox, "a.bin", new ByteArrayInputStream(new byte[5]), 200);
            OutboxCopy.discard(outbox, rel);
            same(left(outbox).length, 0, "left after a discard");
            OutboxCopy.discard(outbox, "../" + outbox.getName()); // not a copy: nothing is removed
            check(outbox.exists(), "the outbox itself");
        });

        test("the page asks to send a file; the core is told of the copy only when it is chosen", () -> {
            FakeCore core = new FakeCore();
            Picking host = new Picking();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("5\nPickAndSendFile\n[\"abc\"]", out);
            same(host.asked, Arrays.asList("contact abc"), "asked the host");
            same(core.calls.size(), 0, "calls before the choice");
            host.last.file("k1/plans.bin");
            same(core.calls, Arrays.asList("file_send {\"contact\":\"abc\",\"file\":\"k1/plans.bin\"}"), "the core");
            same(out.sent, Arrays.asList("ok\n5\n\"done\""), "the answer");
            host.last.file("k1/other.bin"); // an answer counts once
            same(core.calls.size(), 1, "a second answer");

            bridge.onMessage("6\nPickAndSendGroupFile\n[\"g1\",\"c1\",\"\"]", out);
            host.last.file("k2/pic.jpg");
            same(core.calls.get(1), "file_send {\"group\":\"g1\",\"channel\":\"c1\",\"thread\":\"\",\"file\":\"k2/pic.jpg\"}", "a space");
        });

        test("a choice that is cancelled sends nothing", () -> {
            FakeCore core = new FakeCore();
            Picking host = new Picking();
            Out out = new Out();
            new Bridge(core, NOW, url -> {}, host).onMessage("5\nPickAndSendFile\n[\"abc\"]", out);
            host.last.none();
            same(core.calls.size(), 0, "calls");
            same(out.sent, Arrays.asList("ok\n5\nnull"), "the answer");
        });

        test("a copy outside the outbox is not sent, whoever says so", () -> {
            for (String rel : new String[] {"../files/secret.txt", "/data/secret.txt", "k1/../../x", "k1/a\"b", "k1\\a.bin",
                    "a.bin", "k1/", "k1/a/b.bin", "", "k 1/a.bin", "k1/a.bin\n5"}) {
                FakeCore core = new FakeCore();
                Picking host = new Picking();
                Out out = new Out();
                new Bridge(core, NOW, url -> {}, host).onMessage("5\nPickAndSendFile\n[\"abc\"]", out);
                host.last.file(rel);
                same(core.calls.size(), 0, "calls for '" + rel + "'");
                check(out.sent.size() == 1 && out.sent.get(0).startsWith("err\n5\n"), "answer for '" + rel + "': " + out.sent);
            }
        });

        test("keeping a received file is the host's: the page names the transfer and nothing else", () -> {
            FakeCore core = new FakeCore();
            Picking host = new Picking();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("5\nShowTransferFile\n[\"0a1b\"]", out);
            same(host.asked, Arrays.asList("save 0a1b"), "asked the host");
            host.last.none();
            same(out.sent, Arrays.asList("ok\n5\nnull"), "the answer");
            for (String args : new String[] {"[]", "[\"a\",\"b\"]", "[\"a\\b\"]", "[1]"}) {
                bridge.onMessage("6\nShowTransferFile\n" + args, out);
            }
            same(host.asked.size(), 1, "reached the host");
            same(core.calls.size(), 0, "calls of the core");
            new Bridge(core, NOW, url -> {}, NO_HOST).onMessage("4\nShowTransferFile\n[\"a\"]", out);
            check(out.sent.get(out.sent.size() - 1).startsWith("err\n4\n"), "a host with no dialog");
            same(core.calls.size(), 0, "calls of the core after");
        });

        // PHONE-SETTINGS-1: the log and the report are made by the core; the page cannot put text in a file or a share
        test("keeping the log or the report is the host's, and nothing the page sends is read", () -> {
            FakeCore core = new FakeCore();
            Picking host = new Picking();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("3\nExportLogs\n[]", out);
            host.last.file("echofog-logs-2026-12-06-150405.txt");
            same(out.sent, Arrays.asList("ok\n3\n\"echofog-logs-2026-12-06-150405.txt\""), "the name of the file");
            bridge.onMessage("4\nSaveConnectionReport\n[\"text of the page\"]", out);
            host.last.none();
            same(host.asked, Arrays.asList("export logs", "export report"), "asked the host, with the kind it means");
            same(out.sent.get(out.sent.size() - 1), "ok\n4\nnull", "cancelled");
            bridge.onMessage("5\nExportLogs\n[]", out);
            host.last.file("../../x\"");
            same(out.sent.get(out.sent.size() - 1), "ok\n5\nnull", "a name that is not plain is not passed on");
            same(core.calls.size(), 0, "calls of the core");
            new Bridge(core, NOW, url -> {}, NO_HOST).onMessage("6\nExportLogs\n[]", out);
            check(out.sent.get(out.sent.size() - 1).startsWith("err\n6\n"), "a host with no dialog");
        });

        test("the calls to pick a file must be read plainly, and a host without a dialog refuses", () -> {
            FakeCore core = new FakeCore();
            Picking host = new Picking();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            for (String args : new String[] {"[\"a\\\"b\"]", "[]", "[\"a\",\"b\"]", "[1]", "[\"a\",\"b\",\"c\"]"}) {
                bridge.onMessage("7\nPickAndSendFile\n" + args, out);
            }
            bridge.onMessage("8\nPickAndSendGroupFile\n[\"a\"]", out);
            bridge.onMessage("9\nPickAndSendGroupFile\n[\"a\",\"b\\u0022\",\"\"]", out);
            same(host.asked.size(), 0, "reached the host");
            same(out.sent.size(), 7, "answers");
            new Bridge(core, NOW, url -> {}, NO_HOST).onMessage("4\nPickAndSendFile\n[\"a\"]", out);
            check(out.sent.get(out.sent.size() - 1).startsWith("err\n4\n"), "a host with no dialog");
            same(core.calls.size(), 0, "calls of the core");
        });

        // PHONE-SAVED-ALBUM-1: an album is chosen by the host and sent by the command the page cannot call
        test("PickFiles answers the copies the host made, by name and size, and nothing else", () -> {
            FakeCore core = new FakeCore();
            Picking host = new Picking();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("5\nPickFiles\n[\"dm\",\"abc\"]", out);
            same(host.asked, Arrays.asList("many contact abc"), "asked the host");
            host.many.files(Arrays.asList("k1/a.jpg", "k2/b.jpg"), Arrays.asList(10L, 20L));
            same(out.sent, Arrays.asList("ok\n5\n[{\"token\":\"k1/a.jpg\",\"name\":\"a.jpg\",\"size\":10},{\"token\":\"k2/b.jpg\",\"name\":\"b.jpg\",\"size\":20}]"), "the answer");
            same(core.calls.size(), 0, "calls of the core");
        });

        test("a copy that is not one of the outbox, or a choice that is cancelled, is not passed on", () -> {
            FakeCore core = new FakeCore();
            Picking host = new Picking();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("5\nPickFiles\n[\"dm\",\"abc\"]", out);
            host.many.files(Arrays.asList("k1/a.jpg", "../x"), Arrays.asList(1L, 1L));
            check(out.sent.get(0).startsWith("err\n5\n"), "a name outside the outbox: " + out.sent);
            bridge.onMessage("6\nPickFiles\n[\"dm\",\"abc\"]", out);
            host.many.none();
            same(out.sent.get(1), "ok\n6\nnull", "cancelled");
            for (String args : new String[] {"[]", "[\"dm\"]", "[\"x\",\"abc\"]", "[\"dm\",\"a\\\"b\"]", "[\"dm\",\"a\",\"b\"]"}) {
                bridge.onMessage("7\nPickFiles\n" + args, out);
            }
            same(host.asked.size(), 2, "reached the host");
        });

        test("SendPickedAlbum asks the user, then tells the core with the names the page was given", () -> {
            FakeCore core = new FakeCore();
            Picking host = new Picking();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("5\nSendPickedAlbum\n[\"dm\",\"abc\",\"\",\"\",[\"k1/a.jpg\",\"k2/b.jpg\"],\"три \\\"фото\\\"\\n\"]", out);
            same(host.asked, Arrays.asList("album contact abc 2"), "asked the user");
            same(core.calls.size(), 0, "calls before the yes");
            host.confirmation.yes();
            same(core.calls, Arrays.asList("album_send {\"contact\":\"abc\",\"files\":[\"k1/a.jpg\",\"k2/b.jpg\"],\"caption\":\"три \\\"фото\\\"\\n\"}"), "the core");
            host.confirmation.yes(); // a second answer counts for nothing
            same(core.calls.size(), 1, "a second yes");

            bridge.onMessage("6\nSendPickedAlbum\n[\"group\",\"g1\",\"c1\",\"t1\",[\"k1/a.jpg\",\"k2/b.jpg\",\"k3/c.jpg\"],\"\"]", out);
            host.confirmation.yes();
            same(core.calls.get(1), "album_send {\"group\":\"g1\",\"channel\":\"c1\",\"thread\":\"t1\",\"files\":[\"k1/a.jpg\",\"k2/b.jpg\",\"k3/c.jpg\"],\"caption\":\"\"}", "a space");
            bridge.onMessage("7\nSendPickedAlbum\n[\"dm\",\"abc\",\"\",\"\",[\"k1/a.jpg\",\"k2/b.jpg\"],\"\"]", out);
            host.confirmation.no("Cancelled");
            same(core.calls.size(), 2, "a no sends nothing");
            check(out.sent.get(out.sent.size() - 1).startsWith("err\n7\n"), "the page is told");
        });

        test("SendPickedAlbum takes only 2 to 10 plain copies, once each, and a caption it can read", () -> {
            FakeCore core = new FakeCore();
            Picking host = new Picking();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            StringBuilder eleven = new StringBuilder();
            for (int i = 0; i < 11; i++) {
                eleven.append(i == 0 ? "" : ",").append("\"k").append(i).append("/a.jpg\"");
            }
            String[] bad = {
                "[\"dm\",\"abc\",\"\",\"\",[\"k1/a.jpg\"],\"\"]", // one is no album
                "[\"dm\",\"abc\",\"\",\"\",[],\"\"]",
                "[\"dm\",\"abc\",\"\",\"\",[" + eleven + "],\"\"]",
                "[\"dm\",\"abc\",\"\",\"\",[\"k1/a.jpg\",\"k1/a.jpg\"],\"\"]", // the same twice
                "[\"dm\",\"abc\",\"\",\"\",[\"k1/a.jpg\",\"../files/x.jpg\"],\"\"]",
                "[\"dm\",\"abc\",\"\",\"\",[\"k1/a.jpg\",\"/data/x.jpg\"],\"\"]",
                "[\"dm\",\"abc\",\"\",\"\",[\"k1/a.jpg\",\"k2\\\\b.jpg\"],\"\"]",
                "[\"dm\",\"abc\",\"\",\"\",[\"k1/a.jpg\",\"k2/b.jpg\"],7]", // the caption is no string
                "[\"dm\",\"abc\",\"\",\"\",[\"k1/a.jpg\",\"k2/b.jpg\"],\"a\nb\"]", // a raw line break
                "[\"dm\",\"abc\",[\"k1/a.jpg\",\"k2/b.jpg\"],\"\"]",
                "[\"x\",\"abc\",\"\",\"\",[\"k1/a.jpg\",\"k2/b.jpg\"],\"\"]",
                "[\"dm\",\"a\\\"c\",\"\",\"\",[\"k1/a.jpg\",\"k2/b.jpg\"],\"\"]",
            };
            for (String args : bad) {
                bridge.onMessage("8\nSendPickedAlbum\n" + args, out);
            }
            same(host.asked.size(), 0, "reached the host");
            same(out.sent.size(), bad.length, "answers");
            same(core.calls.size(), 0, "calls of the core");
            new Bridge(core, NOW, url -> {}, NO_HOST).onMessage("4\nSendPickedAlbum\n[\"dm\",\"abc\",\"\",\"\",[\"k1/a.jpg\",\"k2/b.jpg\"],\"\"]", out);
            check(out.sent.get(out.sent.size() - 1).startsWith("err\n4\n"), "a host with no dialog");
            same(core.calls.size(), 0, "calls of the core after");
        });

        test("SendPickedFile asks the user and tells the core of one copy, in a chat or in a space", () -> {
            FakeCore core = new FakeCore();
            Picking host = new Picking();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("5\nSendPickedFile\n[\"abc\",\"k1/a.pdf\"]", out);
            same(host.asked, Arrays.asList("album contact abc 1"), "asked the user");
            same(core.calls.size(), 0, "calls before the yes");
            host.confirmation.yes();
            same(core.calls, Arrays.asList("file_send {\"contact\":\"abc\",\"file\":\"k1/a.pdf\"}"), "the core");
            bridge.onMessage("6\nSendPickedGroupFile\n[\"g1\",\"c1\",\"\",\"k2/b.pdf\"]", out);
            host.confirmation.yes();
            same(core.calls.get(1), "file_send {\"group\":\"g1\",\"channel\":\"c1\",\"thread\":\"\",\"file\":\"k2/b.pdf\"}", "a space");
            for (String args : new String[] {"[\"abc\",\"../x\"]", "[\"abc\",\"/data/x\"]", "[\"abc\"]",
                    "[\"abc\",\"k1/a.pdf\",\"k2/b.pdf\"]", "[\"a\\\"c\",\"k1/a.pdf\"]"}) {
                bridge.onMessage("7\nSendPickedFile\n" + args, out);
            }
            same(host.asked.size(), 2, "reached the host");
            same(core.calls.size(), 2, "calls of the core");
            bridge.onMessage("8\nSendPickedFile\n[\"abc\",\"k1/a.pdf\"]", out);
            host.confirmation.no("Cancelled");
            same(core.calls.size(), 2, "a no sends nothing");
        });

        test("a copy of the account: the password goes to the host as written, the page is told only a name", () -> {
            FakeCore core = new FakeCore();
            Picking host = new Picking();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("5\nAccountCopySave\n[\"пароль \\\"x\\\"\"]", out);
            same(host.asked, Arrays.asList("account \"пароль \\\"x\\\"\""), "the host got the password as the page wrote it");
            host.last.file("echofog-account-2026-12-06-190000.fogacc");
            same(out.sent, Arrays.asList("ok\n5\n\"echofog-account-2026-12-06-190000.fogacc\""), "kept");
            bridge.onMessage("6\nAccountCopySave\n[\"p\"]", out);
            host.last.none();
            same(out.sent.get(1), "ok\n6\n\"\"", "cancelled");
            bridge.onMessage("7\nAccountCopySave\n[\"p\"]", out);
            host.last.file("/data/user/0/org.echofog/export/x");
            same(out.sent.get(2), "ok\n7\n\"\"", "a path is not told to the page");
            for (String args : new String[] {"[]", "[1]", "[\"a\",\"b\"]", "[\"a\"] [\"b\"]"}) {
                bridge.onMessage("8\nAccountCopySave\n" + args, out);
            }
            same(host.asked.size(), 3, "reached the host");
            same(core.calls.size(), 0, "calls of the core");
            new Bridge(core, NOW, url -> {}, NO_HOST).onMessage("4\nAccountCopySave\n[\"p\"]", out);
            check(out.sent.get(out.sent.size() - 1).startsWith("err\n4\n"), "a host with no dialog");
        });

        test("a copy of an account is chosen by the host and named by its copy in the outbox, never by an address", () -> {
            FakeCore core = new FakeCore();
            Picking host = new Picking();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("5\nAccountCopyPick\n[]", out);
            same(host.asked, Arrays.asList("account pick"), "asked the host");
            host.last.file("abc_-12/account.fogacc");
            same(out.sent, Arrays.asList("ok\n5\n\"abc_-12/account.fogacc\""), "the name of the copy");
            bridge.onMessage("6\nAccountCopyPick\n[]", out);
            host.last.file("content://media/external/file/1");
            check(out.sent.get(1).startsWith("err\n6\n"), "an address of the system is refused");
            bridge.onMessage("7\nAccountCopyPick\n[]", out);
            host.last.none();
            same(out.sent.get(2), "ok\n7\n\"\"", "nothing chosen");
            bridge.onMessage("8\nAccountCopyPick\n[\"x\"]", out);
            same(host.asked.size(), 3, "arguments are refused");
            same(core.calls.size(), 0, "calls of the core");
        });

        test("SaveTextFile is the host's: it gets the text, the page is told only whether it was kept", () -> {
            FakeCore core = new FakeCore();
            Picking host = new Picking();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("5\nSaveTextFile\n[\"note.txt\",\"привет\\n\\\"мир\\\"\"]", out);
            same(host.asked, Arrays.asList("text note.txt"), "asked the host");
            same(host.saved, "\"привет\\n\\\"мир\\\"\"", "the text as the page wrote it");
            host.last.file("message.txt");
            same(out.sent, Arrays.asList("ok\n5\n\"message.txt\""), "kept");
            bridge.onMessage("6\nSaveTextFile\n[\"a.txt\",\"x\"]", out);
            host.last.none();
            same(out.sent.get(1), "ok\n6\n\"\"", "cancelled: the empty name, as on the computer");
            for (String args : new String[] {"[]", "[\"a.txt\"]", "[\"a\\\\b\",\"x\"]", "[\"a.txt\",1]", "[\"a.txt\",\"x\",\"y\"]"}) {
                bridge.onMessage("7\nSaveTextFile\n" + args, out);
            }
            same(host.asked.size(), 2, "reached the host");
            same(core.calls.size(), 0, "calls of the core");
            new Bridge(core, NOW, url -> {}, NO_HOST).onMessage("4\nSaveTextFile\n[\"a.txt\",\"x\"]", out);
            check(out.sent.get(out.sent.size() - 1).startsWith("err\n4\n"), "a host with no dialog");
        });
    }

    // PHONE-LINK-VIEW-1: an echofog:// link from another app reaches the window, which always asks
    private static void linkTests() {
        test("only an echofog:// VIEW with a plain link is taken", () -> {
            String join = "echofog://join?v=1&card=AbC-123_x";
            same(LinkIntent.of("android.intent.action.VIEW", join), join, "a card link");
            same(LinkIntent.of("android.intent.action.VIEW", "EchoFog://relay/203.0.113.1:443/abc"),
                    "EchoFog://relay/203.0.113.1:443/abc", "the scheme in any case");
            String[] refused = {null, "", "echofog:", "echofog:join", "https://example.org/", "javascript:alert(1)",
                    "file:///data/x", "content://x/y", "fogcontact1:abc", "intent://x#Intent;end", "ECHOFOG//x",
                    "echofog://join?x=a b", "echofog://join?x=a\nb", "echofog://join?x=\"", "echofog://join?x=\\",
                    "echofog://join?x=\u00e9", "echofog://join?x=\u0000", "echofog://" + "a".repeat(LinkIntent.MAX)};
            for (String r : refused) {
                same(LinkIntent.of("android.intent.action.VIEW", r), null, "refused " + (r == null ? "null" : r.length() > 40 ? "long" : r));
            }
            for (String action : new String[] {null, "", "android.intent.action.MAIN", "android.intent.action.SEND",
                    "android.intent.action.APPLICATION_PREFERENCES"}) {
                same(LinkIntent.of(action, join), null, "action " + action);
            }
        });

        test("a link waits for the window, once, and a repeat or junk does not undo it", () -> {
            LinkIntent held = new LinkIntent();
            same(held.take(), "", "nothing yet");
            check(held.offer("android.intent.action.VIEW", "echofog://join?card=one"), "taken");
            check(!held.offer("android.intent.action.VIEW", "https://example.org"), "junk refused");
            check(!held.offer(null, null), "no intent data refused");
            same(held.take(), "echofog://join?card=one", "the first link survives the junk");
            same(held.take(), "", "given once");
            held.offer("android.intent.action.VIEW", "echofog://join?card=one");
            held.offer("android.intent.action.VIEW", "echofog://join?card=two");
            same(held.take(), "echofog://join?card=two", "a repeat intent replaces the waiting link");
        });

        test("the page asks the host for the link that started the app; the core never sees it", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, (name, reply) -> reply.ok(name.equals("link.start") ? "\"x\"" : "null"));
            bridge.onMessage("host\n4\nlink.start", out);
            same(out.sent, Arrays.asList("ok\n4\n\"x\""), "answer");
            same(core.calls, new ArrayList<String>(), "calls of the core");
        });

        test("the page may ask the host for the shared files, their drop and the system settings page", () -> {
            for (String name : Arrays.asList("share.start", "share.drop", "app.settings")) {
                FakeCore core = new FakeCore();
                Out out = new Out();
                Bridge bridge = new Bridge(core, NOW, url -> {}, (n, reply) -> reply.ok(n.equals(name) ? "\"x\"" : "null"));
                bridge.onMessage("host\n4\n" + name, out);
                same(out.sent, Arrays.asList("ok\n4\n\"x\""), name);
                same(core.calls, new ArrayList<String>(), "calls of the core for " + name);
            }
        });

        test("the manifest takes echofog:// links by VIEW and verifies no web link", () -> {
            String m = new String(java.nio.file.Files.readAllBytes(java.nio.file.Paths.get("main/AndroidManifest.xml")),
                    StandardCharsets.UTF_8);
            check(m.contains("android.intent.action.VIEW"), "VIEW");
            check(m.contains("android.intent.category.BROWSABLE"), "BROWSABLE");
            check(m.contains("android:scheme=\"echofog\""), "scheme echofog");
            check(!m.contains("autoVerify"), "no verified web links");
            check(!m.contains("android:scheme=\"http"), "no web page");
        });
    }

    /** The sounds of the notification channels: ids that are new, files that exist, an address the system can play. */
    private static void noticeSoundTests() {
        test("notice sounds: a channel keeps its sound, so the ids are new and the old ones are removed", () -> {
            same(NoticeSounds.MESSAGES, "messages_v2", "messages");
            same(NoticeSounds.MENTIONS, "mentions_v2", "mentions");
            same(NoticeSounds.RING, "ring_v2", "ring");
            for (String id : new String[] {NoticeSounds.MESSAGES, NoticeSounds.MENTIONS, NoticeSounds.RING}) {
                for (String old : NoticeSounds.OLD) {
                    check(!old.equals(id), "an old id is reused: " + id);
                }
            }
            same(NoticeSounds.OLD.length, 3, "old ids");
        });
        test("notice sounds: the address of a raw resource and the file behind it", () -> {
            same(NoticeSounds.uri("org.echofog.android", "ef_ring"), "android.resource://org.echofog.android/raw/ef_ring", "uri");
            for (String raw : new String[] {NoticeSounds.MESSAGE_RAW, NoticeSounds.MENTION_RAW, NoticeSounds.RING_RAW}) {
                java.io.File wav = new java.io.File("main/res/raw/" + raw + ".wav");
                check(wav.isFile() && wav.length() > 5000, "no sound file for " + raw);
                check(raw.equals(raw.toLowerCase(java.util.Locale.ROOT)) && !raw.contains("."), "a resource name: " + raw);
            }
        });
        test("notice sounds: a ring vibrates with a pause first", () -> {
            check(NoticeSounds.RING_VIBRATION.length >= 2 && NoticeSounds.RING_VIBRATION[0] == 0, "the pattern starts with a pause");
        });
    }

    /** GUEST-BOOTSTRAP: a yes to a new device waits for the owner of the phone. */
    private static void linkOwnerTests() {
        test("a yes to a new device reaches the core only after the owner confirmed", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            List<Bridge.Confirmation> asked = new ArrayList<>();
            Bridge.Host host = new Bridge.Host() {
                @Override
                public void request(String name, Bridge.Reply reply) {}

                @Override
                public void proveOwner(Bridge.Confirmation answer) {
                    asked.add(answer);
                }
            };
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("1\nLinkDeviceConfirm\n[true,\"482 913\",\"\"]", out);
            same(core.calls, new ArrayList<String>(), "nothing before the answer");
            asked.get(0).no("no");
            same(core.calls, new ArrayList<String>(), "refused: nothing reaches the core");
            same(out.sent, Arrays.asList("err\n1\nno"), "the page is told");
            bridge.onMessage("2\nLinkDeviceConfirm\n[true,\"482 913\",\"\"]", out);
            asked.get(1).yes();
            same(core.calls, Arrays.asList("LinkDeviceConfirm [true,\"482 913\",\"\"]"), "confirmed: it goes");
        });

        test("a no needs nobody's proof, and a call that is not plain is refused", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            Bridge bridge = new Bridge(core, NOW, url -> {}, NO_HOST);
            bridge.onMessage("1\nLinkDeviceConfirm\n[false,\"\",\"\"]", out);
            same(core.calls, Arrays.asList("LinkDeviceConfirm [false,\"\",\"\"]"), "a no goes");
            bridge.onMessage("2\nLinkDeviceConfirm\n[true]", out);
            bridge.onMessage("4\nLinkDeviceConfirm\n[false,\"\"]", out); // a call without the digits is not read
            bridge.onMessage("3\nLinkDeviceConfirm\n[true,\"482 913\",\"\"]", out); // a host that cannot ask refuses
            same(core.calls.size(), 1, "no yes without a host that asks");
        });
        test("taking the account over reaches the core only after the owner confirmed", () -> {
            FakeCore core = new FakeCore();
            Out out = new Out();
            List<Bridge.Confirmation> asked = new ArrayList<>();
            Bridge.Host host = new Bridge.Host() {
                @Override
                public void request(String name, Bridge.Reply reply) {}

                @Override
                public void proveTakeOver(Bridge.Confirmation answer) {
                    asked.add(answer);
                }
            };
            Bridge bridge = new Bridge(core, NOW, url -> {}, host);
            bridge.onMessage("1\nTakeOverAccount\n[\"\"]", out);
            same(core.calls, new ArrayList<String>(), "nothing before the answer");
            asked.get(0).yes();
            same(core.calls, Arrays.asList("TakeOverAccount [\"\"]"), "confirmed: it goes");
            Bridge bare = new Bridge(core, NOW, url -> {}, NO_HOST);
            bare.onMessage("2\nTakeOverAccount\n[\"\"]", out);
            same(core.calls.size(), 1, "a host that cannot ask refuses");
        });
        test("a typed phrase restores an account, a new phrase makes one", () -> {
            // the screens need Android to run: what they call is read from their source (we run in app/src)
            String screens;
            try {
                screens = new String(java.nio.file.Files.readAllBytes(
                        java.nio.file.Paths.get("main/java/org/echofog/android/AccountScreens.java")),
                        java.nio.charset.StandardCharsets.UTF_8);
            } catch (java.io.IOException e) {
                throw new AssertionError(e);
            }
            check(screens.contains("seal(typed.getText().toString(), true, go, status)"), "the restore screen");
            check(screens.contains("seal(phrase, false, go, status)"), "the screen of a new phrase");
            int branch = screens.indexOf("if (typed) {");
            int restored = screens.indexOf("Mobile.restoreAccount(");
            int made = screens.indexOf("Mobile.createAccount(");
            check(branch >= 0 && branch < restored && restored < made, "a typed phrase is restored, a new one made");
        });
        current = "linkOwner";
        check(LinkOwner.way(false, 35) == LinkOwner.Way.NO_LOCK, "no screen lock: the person is told");
        check(LinkOwner.way(true, 30) == LinkOwner.Way.PROMPT, "Android 11: the system prompt");
        check(LinkOwner.way(true, 29) == LinkOwner.Way.KEYGUARD, "before it: the lock screen");
    }

    /** MULTIDEVICE-2B-5: the steps of the first-run screen "Sign in from another device". */
    private static void linkStepTests() {
        current = "linkSteps";
        // GUEST-BOOTSTRAP: no invitation within the limit is an error, not an endless "Starting"
        check(!LinkSteps.startTimedOut("", 1_000, 1_000 + LinkSteps.START_LIMIT_MS - 1), "still within the limit");
        check(LinkSteps.startTimedOut("", 1_000, 1_000 + LinkSteps.START_LIMIT_MS), "the limit passed: an error");
        check(LinkSteps.startTimedOut(null, 1_000, 1_000 + LinkSteps.START_LIMIT_MS), "null is no invitation");
        check(!LinkSteps.startTimedOut("echofog://link/1?x", 1_000, 1_000_000), "an invitation never times out");
        check(LinkSteps.entryLines(" a \r\n\n b ").equals(java.util.Arrays.asList("a", "b")), "one line a server, blanks dropped");
        check(LinkSteps.entryLines("  ").isEmpty() && LinkSteps.entryLines(null).isEmpty(), "no lines");
        check(LinkSteps.countryCode(" UA ").equals("ua"), "the typed country");
        check(LinkSteps.telephonyCountry("pl", "ua").equals("pl"), "the network says where the phone is");
        check(LinkSteps.telephonyCountry("", "UA").equals("ua") && LinkSteps.telephonyCountry(null, "ua").equals("ua"), "else the SIM");
        check(LinkSteps.telephonyCountry("", null).isEmpty(), "neither: the person says it");
        check(LinkSteps.countryCode("").isEmpty() && LinkSteps.countryCode(null).isEmpty()
                && LinkSteps.countryCode("ukr").isEmpty() && LinkSteps.countryCode("1a").isEmpty(), "not a country");
        check(LinkSteps.of("", "", false, "") == LinkSteps.Step.STARTING, "no invitation yet: starting");
        check(LinkSteps.of(null, null, false, null) == LinkSteps.Step.STARTING, "nulls are no answer");
        check(LinkSteps.of("echofog://link/1?x", "", false, "") == LinkSteps.Step.INVITATION, "an invitation, nobody answered");
        check(LinkSteps.of("echofog://link/1?x", "482913", false, "") == LinkSteps.Step.CODE, "the digits are shown to compare");
        check(LinkSteps.of("echofog://link/1?x", "482913", true, "") == LinkSteps.Step.CONFIRMED, "matched: wait for the main device");
        check(LinkSteps.of("echofog://link/1?x", "482913", true, "copy") == LinkSteps.Step.DONE, "the profile is made");
        check(LinkSteps.of("", "", false, "nocopy") == LinkSteps.Step.DONE, "done wins over the rest");
        check("482 913".equals(LinkSteps.digits("482913")), "digits in two groups");
        check("482 913".equals(LinkSteps.digits("482 913")), "digits already grouped");
        check("".equals(LinkSteps.digits(null)), "no digits");
        check(LinkSteps.withoutCopy("nocopy") && !LinkSteps.withoutCopy("copy"), "the notice is for a link without the copy only");
        check(LinkSteps.POLL_MS >= 500, "the core is not asked in a tight loop");
    }

    // auto-lan.md section 8: a router named by its hardware keeps its identifier, any other network is told apart
    // only for the connection
    private static void lanTests() {
        current = "lan";
        byte[] hw = {(byte) 0xfe, (byte) 0x80, 0, 0, 0, 0, 0, 0, 2, 17, 34, (byte) 0xff, (byte) 0xfe, 51, 68, 85};
        byte[] plain = new byte[16];
        plain[0] = (byte) 0xfe;
        plain[1] = (byte) 0x80;
        plain[15] = 1;
        java.util.List<String> dns = java.util.Arrays.asList("192.168.1.1", "192.168.1.2");
        java.util.List<String> turned = java.util.Arrays.asList("192.168.1.2", "192.168.1.1");
        String home = LanNetwork.id("192.168.1.1", 24, dns, "lan", hw, 1);
        check(home.startsWith("net:") && home.length() == 36, "a router with a hardware address is remembered: " + home);
        same(LanNetwork.id("192.168.1.1", 24, turned, "lan", hw, 2), home, "the same router on another day");
        byte[] other = hw.clone();
        other[15] = 86;
        check(!home.equals(LanNetwork.id("192.168.1.1", 24, dns, "lan", other, 1)), "another router with the same addresses");
        for (byte[] six : new byte[][] {null, plain}) {
            String once = LanNetwork.id("192.168.1.1", 24, dns, "lan", six, 7);
            check(once.startsWith("tmp:"), "nothing names the router: " + once);
            check(!once.equals(LanNetwork.id("192.168.1.1", 24, dns, "lan", six, 8)), "the next connection is another network");
        }
    }

    private static void lanHoldTests() {
        LanHold hold = new LanHold();
        check(!hold.multicast(true), "no socket, no multicast");
        hold.listening(true);
        check(hold.multicast(true), "open sockets on screen");
        check(!hold.multicast(false), "not in the background");
        check(hold.multicast(true), "back on screen with the same sockets");
        hold.listening(false);
        check(!hold.multicast(true), "the search is off");

        hold.signIn("cafe", true);
        check(hold.signIn("cafe") && !hold.signIn("home"), "known before the addresses of the network are");
        hold.signIn("cafe", false);
        check(!hold.signIn("cafe"), "signed in");
        hold.signIn("cafe", true);
        hold.lost("cafe");
        check(!hold.signIn("cafe"), "a lost network is forgotten");
    }

    public static void main(String[] args) {
        lanHoldTests();
        linkTests();
        linkStepTests();
        callTests();
        cameraTests();
        lifecycleTests();
        stateTests();
        alertTests();
        chatNoticeTests();
        choiceTests();
        shareTests();
        hostRequestTests();
        jobTests();
        bridgeTests();
        linkOwnerTests();
        confirmTests();
        avatarTests();
        voiceTests();
        quizTests();
        phraseTests();
        sealingTests();
        lanTests();
        assetTests();
        blobTests();
        backTests();
        fileTests();
        noticeSoundTests();
        System.out.println(failures == 0 ? "OK" : failures + " failure(s)");
        System.exit(failures == 0 ? 0 : 1);
    }
}
