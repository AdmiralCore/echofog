#!/usr/bin/env bash
# Builds the test harness (instrumentation over the debug app) with the SDK's tools alone. It must be
# signed with the same key as the app it instruments: the one in ../build, made by ../build.sh.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
out="$here/build"
: "${ANDROID_HOME:?set ANDROID_HOME}" "${JAVA_HOME:?set JAVA_HOME}"
if command -v cygpath >/dev/null; then
  w() { cygpath -w "$1"; }
  u() { cygpath -u "$1"; }
  SEP=';'
  EXE='.exe'
else
  w() { printf '%s' "$1"; }
  u() { printf '%s' "$1"; }
  SEP=':'
  EXE=''
fi
tools="$(u "$ANDROID_HOME")/build-tools/${BUILD_TOOLS:-35.0.1}"
android_jar="$(u "$ANDROID_HOME")/platforms/android-35/android.jar"
export PATH="$(u "$JAVA_HOME")/bin:$PATH"
keystore="${EF_DEBUG_KEYSTORE:-$here/../build/debug.keystore}"
[ -f "$keystore" ] || { echo "no debug key: build the app first" >&2; exit 1; }
rm -rf "$out"
mkdir -p "$out/classes" "$out/dex"

"$tools/aapt2$EXE" link -I "$(w "$android_jar")" --manifest "$(w "$here/AndroidManifest.xml")" \
  --min-sdk-version 26 --target-sdk-version 35 -o "$(w "$out/unaligned.apk")"
javac -encoding UTF-8 -source 8 -target 8 -Xlint:-options \
  -bootclasspath "$(w "$android_jar")$SEP$(w "$tools/core-lambda-stubs.jar")" \
  -d "$(w "$out/classes")" "$(w "$here/java/org/echofog/harness/Harness.java")"
classes=()
while IFS= read -r f; do classes+=("$(w "$f")"); done < <(find "$out/classes" -name '*.class')
java -cp "$(w "$tools/lib/d8.jar")" com.android.tools.r8.D8 --debug --min-api 26 --lib "$(w "$android_jar")" \
  --output "$(w "$out/dex")" "${classes[@]}"
jar -u -M -f "$(w "$out/unaligned.apk")" -C "$(w "$out/dex")" classes.dex
"$tools/zipalign$EXE" -f 4 "$(w "$out/unaligned.apk")" "$(w "$out/aligned.apk")"
java -jar "$(w "$tools/lib/apksigner.jar")" sign --ks "$(w "$keystore")" --ks-pass pass:android \
  --key-pass pass:android --out "$(w "$out/harness.apk")" "$(w "$out/aligned.apk")"
rm -f "$out/unaligned.apk" "$out/aligned.apk"
echo "== done: $out/harness.apk"
