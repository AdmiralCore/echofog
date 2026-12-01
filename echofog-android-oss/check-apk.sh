#!/usr/bin/env bash
# What a signed and aligned package can still get wrong: usage check-apk.sh <apk> [aapt2]
# With aapt2 the manifest is checked too: only the window is open to other apps, and no backup.
# (aapt2 on Windows writes asset names with backslashes, and the device then finds none of them).
set -euo pipefail
apk="$1"
names="$(unzip -Z1 "$apk")"
fail=0
bad() {
  echo "check-apk: $1" >&2
  fail=1
}
if printf '%s\n' "$names" | grep -qF '\'; then bad "an entry name has a backslash"; fi
for need in AndroidManifest.xml resources.arsc classes.dex assets/www/index.html assets/www/theme-boot.js; do
  printf '%s\n' "$names" | grep -qxF "$need" || bad "no $need"
done
# every file the page names must be there
for ref in $(unzip -p "$apk" assets/www/index.html 2>/dev/null | grep -oE '(src|href)="/[^"]+"' | cut -d'"' -f2); do
  printf '%s\n' "$names" | grep -qxF "assets/www$ref" || bad "index.html names $ref, which is not packed"
done
printf '%s\n' "$names" | grep -qE '^lib/[^/]+/libgojni\.so$' || bad "no native core"
# Android 11+ refuses to install a package whose resource table is compressed
unzip -Zv "$apk" resources.arsc | grep -qE 'compression method: +none \(stored\)' || bad "resources.arsc is compressed"
if [ -n "${2:-}" ]; then
  tree="$("$2" dump xmltree "$(command -v cygpath >/dev/null && cygpath -w "$apk" || echo "$apk")" --file AndroidManifest.xml)"
  [ "$(printf '%s\n' "$tree" | grep -cE ':exported\(0x[0-9a-f]+\)=true')" = 1 ] || bad "not exactly one exported component"
  printf '%s\n' "$tree" | grep -qE ':allowBackup\(0x[0-9a-f]+\)=false' || bad "backup is not switched off"
fi
[ "$fail" = 0 ] && echo "check-apk: ok"
exit "$fail"
