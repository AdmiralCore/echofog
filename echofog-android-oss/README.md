# EchoFog for Android (first debug build)

A thin Java host around two things that already exist: the v2 core (`echofog-core-oss/mobile`, bound with
gomobile) and the desktop interface (`echofog-desktop-oss/frontend`) in a web view. Design:
[docs/design/android-client.md](../docs/design/android-client.md).

**What works:** the core starts in a foreground service, its account sealed by a key of the Android Keystore;
the interface loads from the package and talks to the core over a message port. The core follows the window
and the service (foreground, limited, suspended). Without the service (the notification's button gives the
connection up until the app is opened again) a scheduled job fetches the mailbox about every 15 minutes, with
no push service. A new message shows a notification that says only "New message". **What does not yet:** the
binding's list of methods for the screens is empty, so the login screen says "Not available on Android yet".
The binding has no bootstrap or connection keeper, and there are no calls, invite links or VPN.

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
