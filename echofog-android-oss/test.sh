#!/usr/bin/env bash
# JVM tests of the host parts that need no Android. Needs a JDK 17 (JAVA_HOME) and nothing else.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
bin="${JAVA_HOME:+$JAVA_HOME/bin/}"
out="$here/build/test-classes"
rm -rf "$out"
mkdir -p "$out"
cd "$here/app/src"
"${bin}javac" -encoding UTF-8 -Xlint:all -d "$(command -v cygpath >/dev/null && cygpath -w "$out" || echo "$out")" \
  main/java/org/echofog/android/Back.java \
  main/java/org/echofog/android/LinkIntent.java \
  main/java/org/echofog/android/ShareIn.java \
  main/java/org/echofog/android/Bridge.java \
  main/java/org/echofog/android/OutboxCopy.java \
  main/java/org/echofog/android/CallGate.java \
  main/java/org/echofog/android/AudioRoute.java \
  main/java/org/echofog/android/Ringer.java \
  main/java/org/echofog/android/NoticeSounds.java \
  main/java/org/echofog/android/PhraseProblem.java \
  main/java/org/echofog/android/PhraseQuiz.java \
  main/java/org/echofog/android/Sealing.java \
  main/java/org/echofog/android/LinkSteps.java main/java/org/echofog/android/LinkOwner.java \
  main/java/org/echofog/android/Assets.java \
  main/java/org/echofog/android/AvatarPick.java \
  main/java/org/echofog/android/VoiceGate.java \
  main/java/org/echofog/android/CoreLifecycle.java \
  main/java/org/echofog/android/CoreState.java \
  main/java/org/echofog/android/Alerts.java \
  main/java/org/echofog/android/ChatNotices.java \
  main/java/org/echofog/android/CoreText.java \
  main/java/org/echofog/android/NoticeQueue.java \
  main/java/org/echofog/android/FetchRun.java \
  main/java/org/echofog/android/ConnectionChoice.java \
  main/java/org/echofog/android/SealedBlob.java \
  main/java/org/echofog/android/LanNetwork.java main/java/org/echofog/android/LanHold.java \
  test/java/org/echofog/android/HostTests.java
"${bin}java" -cp "$(command -v cygpath >/dev/null && cygpath -w "$out" || echo "$out")" org.echofog.android.HostTests
