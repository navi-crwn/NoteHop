#!/usr/bin/env bash
# Replaces DOMPurify and Mermaid in web/static/vendor with the versions below, from the npm registry, and writes the
# versions in docs/REFERENCE.md. Every package is checked against the SHA-512 the registry gives for it; nothing is
# replaced unless both are right. Nothing of the packages is run. Afterwards: go build, then scripts/e2e-all.sh.
#   ./scripts/update-vendor.sh                              the versions below
#   PURIFY=3.5.1 MERMAID=11.17.0 ./scripts/update-vendor.sh others
set -euo pipefail
cd "$(dirname "$0")/.."
PURIFY="${PURIFY:-3.5.0}" MERMAID="${MERMAID:-11.16.1}" REGISTRY="${REGISTRY:-https://registry.npmjs.org}"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT

get() {   # NAME VERSION FILE: package/FILE of that version, as $tmp/NAME.js
  local want have
  curl -fsS --max-time 60 "$REGISTRY/$1/$2" -o "$tmp/$1.json" || { echo "$1 $2: not found at $REGISTRY" >&2; exit 1; }
  want="$(python3 -I -c 'import json, sys; print(json.load(open(sys.argv[1]))["dist"]["integrity"])' "$tmp/$1.json")"
  curl -fsS --max-time 300 "$REGISTRY/$1/-/$1-$2.tgz" -o "$tmp/$1.tgz"
  have="sha512-$(openssl dgst -sha512 -binary "$tmp/$1.tgz" | openssl base64 -A)"
  [ "$want" = "$have" ] || { echo "$1 $2: the package is not the one the registry describes. Nothing was changed." >&2; exit 1; }
  tar -xOzf "$tmp/$1.tgz" "package/$3" >"$tmp/$1.js"
  grep -qF "$2" "$tmp/$1.js" || { echo "$1 $2: $3 does not name this version. Nothing was changed." >&2; exit 1; }
}
get dompurify "$PURIFY" dist/purify.min.js
get mermaid "$MERMAID" dist/mermaid.min.js

cat "$tmp/dompurify.js" >web/static/vendor/purify.min.js
cat "$tmp/mermaid.js" >web/static/vendor/mermaid.min.js
sed -i.old -E "s/DOMPurify [0-9.]+[0-9]/DOMPurify $PURIFY/; s/Mermaid [0-9.]+[0-9] \(MIT/Mermaid $MERMAID (MIT/" docs/REFERENCE.md && rm docs/REFERENCE.md.old
echo "DOMPurify $PURIFY and Mermaid $MERMAID are in web/static/vendor:"
sha256sum web/static/vendor/purify.min.js web/static/vendor/mermaid.min.js
