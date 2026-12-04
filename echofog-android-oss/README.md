# EchoFog for Android (first debug build)

A thin Java host around two things that already exist: the v2 core (`echofog-core-oss/mobile`, bound with
gomobile) and the desktop interface (`echofog-desktop-oss/frontend`) in a web view. Design:
[docs/design/android-client.md](../docs/design/android-client.md).

**What works:** a clean install makes a new account (the phrase is shown on a native screen that cannot be captured,
and three of its words are asked for before the account is made) or restores one from its phrase; the account is sealed by a key of the Android Keystore. The
interface loads from the package and talks to the core over a message port: the desktop's screens, with login,
contacts, direct chats, spaces and the country and entry node cards answered
([list](../docs/design/android-bridge-contract.md)). The host asks before the country, the entry node or a
contact changes. The core follows the window and the service (foreground, limited, suspended). Staying
connected is opt-in: the app asks once; without a yes there is no service, and a scheduled job fetches the
mailbox about every 15 minutes, with no push service. A new message shows a notification that says only "New
message"; a stranger's request is quiet.
**What does not yet:** files and most settings; locking the app with a password; showing the phrase again; a
phrase with an extra passphrase; video calls, calls of groups and voice rooms (a voice call of two rings and has its
screen: `Ringer`, `CallGate`; it rings only while the app is connected, there is no push); an entry list (one entry node is kept, and one given as a link stops working
when the link's card expires); VPN. The core's own texts are Russian in both languages.

## Test harness

`harness/` is test tooling, not a part of the app: an instrumentation package that gives the running debug build
the binding's named commands (join, contacts, messages). The system runs it only
over a package signed with the same key.

```bash
./harness/build.sh                         # after ./build.sh, with the same debug key
adb install -r harness/build/harness.apk
python harness/ctl.py up                   # see the head of ctl.py for the commands
python harness/ctl.py down                 # ends the app's process too
```

## Build

Tools: an Android SDK with `platforms;android-35` and `build-tools;35.0.1`, an NDK (r27d tried), JDK 17,
Go as `echofog-core-oss/go.mod` names it, and Node. The script uses no Gradle and no Maven packages.

```bash
export ANDROID_HOME=…  ANDROID_NDK_HOME=…  JAVA_HOME=…
(cd ../echofog-desktop-oss/frontend && npm ci)
./build.sh                      # -> build/outputs/app-debug.apk
ABIS=android/arm64 ./build.sh   # one architecture only
```

The package is signed with a debug key made in `build/` (a test key with the usual public password): remove
the app before installing a build signed with another one. Neither the key, the `.aar` nor the `.apk` go to
git.

## Tests

```bash
./test.sh                          # the host's parts that need no Android (JDK only)
(cd ../echofog-desktop-oss/frontend && npm test)   # includes the bridge adapter
./check-apk.sh build/outputs/app-debug.apk         # build.sh runs it too
```
