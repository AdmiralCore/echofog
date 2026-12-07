#!/usr/bin/env bash
# Builds build/outputs/app-debug.apk with the tools of the Android SDK and the JDK alone: no Gradle,
# nothing fetched by this script itself. Needs ANDROID_HOME, ANDROID_NDK_HOME, JAVA_HOME (17), Go,
# Node and the frontend's node_modules (npm ci). See README.md.
#
#   ABIS=android/arm64,android/amd64   what to build (amd64 is for the emulator)
#   SKIP_CORE=1                        reuse build/core.aar
#   ENTRY_LIST, ENTRY_LIST_KEY         a signed entry list for the core (scripts/entry-list.sh there)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(dirname "$here")"
core="$repo/echofog-core-oss"
front="$repo/echofog-desktop-oss/frontend"
app="$here/app/src/main"
out="$here/build"
: "${ANDROID_HOME:?set ANDROID_HOME}" "${ANDROID_NDK_HOME:?set ANDROID_NDK_HOME}" "${JAVA_HOME:?set JAVA_HOME}"
ABIS="${ABIS:-android/arm64,android/amd64}"
API_MIN=26
API_TARGET=35

# Windows tools take Windows paths and ";" between classpath entries.
if command -v cygpath >/dev/null; then
  w() { cygpath -w "$1"; }
  SEP=';'
  EXE='.exe'
else
  w() { printf '%s' "$1"; }
  SEP=':'
  EXE=''
fi
unixpath() { if command -v cygpath >/dev/null; then cygpath -u "$1"; else printf '%s' "$1"; fi; }
sdk="$(unixpath "$ANDROID_HOME")"
jdk="$(unixpath "$JAVA_HOME")"
tools="$sdk/build-tools/${BUILD_TOOLS:-35.0.1}"
android_jar="$sdk/platforms/android-$API_TARGET/android.jar"
export PATH="$jdk/bin:$PATH"

mkdir -p "$out/outputs"

echo "== core: gomobile bind ($ABIS)"
if [ -z "${SKIP_CORE:-}" ]; then
  (
    source "$core/scripts/entry-list.sh"
    cd "$core"
    export GOWORK=off GOTOOLCHAIN="go$(sed -n 's/^go \([0-9.]*\)$/\1/p' go.mod)"
    # gomobile and gobind of the version go.mod pins, as CI builds them
    GOBIN="$(w "$out/bin")" go install golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind
    PATH="$out/bin:$PATH" "$out/bin/gomobile$EXE" bind -target="$ABIS" -androidapi $API_MIN \
      -ldflags="-s -w${ENTRY_LDFLAGS:+ $ENTRY_LDFLAGS}" ${ENTRY_OVERLAY:+-overlay="$ENTRY_OVERLAY"} -o "$(w "$out/core.aar")" ./mobile
  )
fi
rm -rf "$out/aar"
mkdir -p "$out/aar"
(cd "$out/aar" && jar -xf "$(w "$out/core.aar")")

echo "== interface: the desktop frontend"
(cd "$front" && npm run build >"$out/frontend.log" 2>&1) || { tail -20 "$out/frontend.log"; exit 1; }

echo "== resources"
rm -rf "$out/gen" "$out/classes" "$out/dex" "$out/pkg" && mkdir -p "$out/gen" "$out/classes" "$out/dex" "$out/pkg"
"$tools/aapt2$EXE" compile --dir "$(w "$app/res")" -o "$(w "$out/res.zip")"
"$tools/aapt2$EXE" link -I "$(w "$android_jar")" --manifest "$(w "$app/AndroidManifest.xml")" \
  --java "$(w "$out/gen")" --debug-mode \
  --min-sdk-version $API_MIN --target-sdk-version $API_TARGET \
  -o "$(w "$out/base.apk")" "$(w "$out/res.zip")"

echo "== java"
sources=()
while IFS= read -r f; do sources+=("$(w "$f")"); done < <(find "$app/java" "$out/gen" -name '*.java')
# android.jar is the platform; the stubs let javac compile lambdas against it
javac -encoding UTF-8 -source 8 -target 8 -Xlint:-options \
  -bootclasspath "$(w "$android_jar")$SEP$(w "$tools/core-lambda-stubs.jar")" \
  -classpath "$(w "$out/aar/classes.jar")" -d "$(w "$out/classes")" "${sources[@]}"
classes=()
while IFS= read -r f; do classes+=("$(w "$f")"); done < <(find "$out/classes" -name '*.class')
java -cp "$(w "$tools/lib/d8.jar")" com.android.tools.r8.D8 --debug --min-api $API_MIN \
  --lib "$(w "$android_jar")" --output "$(w "$out/dex")" "${classes[@]}" "$(w "$out/aar/classes.jar")"

echo "== package"
cp "$out"/dex/classes*.dex "$out/pkg/"
mkdir -p "$out/pkg/lib" "$out/pkg/assets/www"
cp -r "$out/aar/jni/." "$out/pkg/lib/"
# jar writes the names of the assets: aapt2 -A on Windows writes them with backslashes
cp -r "$front/dist/." "$out/pkg/assets/www/"
cp "$out/base.apk" "$out/unaligned.apk"
jar -u -M -f "$(w "$out/unaligned.apk")" -C "$(w "$out/pkg")" .
"$tools/zipalign$EXE" -f -p 4 "$(w "$out/unaligned.apk")" "$(w "$out/aligned.apk")"

# the usual debug key with its public password; it signs test builds only and stays in build/
keystore="${EF_DEBUG_KEYSTORE:-$out/debug.keystore}"
if [ ! -f "$keystore" ]; then
  keytool -genkeypair -keystore "$(w "$keystore")" -storepass android -keypass android -alias androiddebugkey \
    -dname "CN=Android Debug,O=Android,C=US" -keyalg RSA -keysize 2048 -validity 10000 >/dev/null
fi
apk="$out/outputs/app-debug.apk"
java -jar "$(w "$tools/lib/apksigner.jar")" sign --ks "$(w "$keystore")" --ks-pass pass:android \
  --key-pass pass:android --out "$(w "$apk")" "$(w "$out/aligned.apk")"
java -jar "$(w "$tools/lib/apksigner.jar")" verify "$(w "$apk")"
"$tools/zipalign$EXE" -c -p 4 "$(w "$apk")"
bash "$here/check-apk.sh" "$apk" "$tools/aapt2$EXE"
rm -f "$out/base.apk" "$out/unaligned.apk" "$out/aligned.apk"
echo "== done: $apk ($(du -h "$apk" | cut -f1))"
