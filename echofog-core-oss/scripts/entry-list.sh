# Sourced by the build scripts of the window and of the APK: puts a signed entry list into the build
# without writing it into the tree.
#
#   ENTRY_LIST      the signed list file (efv2-release bootstrap-sign)
#   ENTRY_LIST_KEY  the public key it is checked with: "ed25519:..." or a .pub file
#
# With neither set nothing changes. Otherwise it adds -overlay to GOFLAGS and sets ENTRY_OVERLAY (for
# gomobile, which takes -overlay itself) and ENTRY_LDFLAGS, which the caller appends to its -ldflags. A list that does not pass the key stops the build.
ENTRY_LDFLAGS=""
ENTRY_OVERLAY=""
if [ -n "${ENTRY_LIST:-}${ENTRY_LIST_KEY:-}" ]; then
  if [ -z "${ENTRY_LIST:-}" ] || [ -z "${ENTRY_LIST_KEY:-}" ]; then
    echo "entry list: set both ENTRY_LIST and ENTRY_LIST_KEY, or neither" >&2
    exit 1
  fi
  [ -f "$ENTRY_LIST" ] || { echo "entry list: no file $ENTRY_LIST" >&2; exit 1; }
  entry_key="$ENTRY_LIST_KEY"
  [ ! -f "$entry_key" ] || entry_key="$(tr -d '
' <"$entry_key")"
  entry_core="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
  entry_list="$(cd "$(dirname "$ENTRY_LIST")" && pwd)/$(basename "$ENTRY_LIST")"
  entry_ov="$(mktemp -d)/overlay.json"
  entry_w() { if command -v cygpath >/dev/null; then cygpath -m "$1"; else printf '%s' "$1"; fi; }
  (cd "$entry_core" && GOWORK=off go run ./cmd/efv2-release bootstrap-overlay     --list "$(entry_w "$entry_list")" --keys "$entry_key"     --core "$(entry_w "$entry_core")" --out "$(entry_w "$entry_ov")")
  entry_ov="$(entry_w "$entry_ov")"
  case "$entry_ov" in *" "*) echo "entry list: GOFLAGS cannot hold a path with spaces: $entry_ov" >&2; exit 1 ;; esac
  ENTRY_OVERLAY="$entry_ov"
  export GOFLAGS="${GOFLAGS:+$GOFLAGS }-overlay=$entry_ov"
  ENTRY_LDFLAGS="-X github.com/echofog/echofog-core/internal/v2/bootstrap.listKeysSpec=$entry_key"
  echo "entry list: built in from $entry_list"
fi
