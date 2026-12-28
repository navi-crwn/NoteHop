#!/usr/bin/env bash
# A fresh install with Docker must come up and be able to write its database: the data folder belongs to the person who
# ran install.sh, not to the user inside the image. Installs a copy of this checkout into a temporary folder and starts it.
#   ./scripts/check-docker-install.sh [port]
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"; port="${1:-18085}"; t="$(mktemp -d)"; app="$t/${NAME:-notehop-install-check}"
trap 'cd "$app" 2>/dev/null && docker compose -f compose.local.yml down --rmi local -v >/dev/null 2>&1; rm -rf "$t"' EXIT
mkdir "$app"; (cd "$root" && git ls-files -z | tar --null -T - -cf -) | tar -xf - -C "$app"
[ -z "${INSTALL_SH:-}" ] || cp "$INSTALL_SH" "$app/install.sh" # to see an older installer fail
cd "$app"; git init -q .
bash ./install.sh -y --no-star --run docker --port "$port" --url "http://127.0.0.1:$port" --data "$app/data" --hub existing \
  --hub-url https://hub.example.test --hub-secret 0123456789012345678901234567890123456789 >"$t/install.log" 2>&1 || { cat "$t/install.log"; echo "FAIL install.sh"; exit 1; }
docker compose -f compose.local.yml up -d --build >"$t/up.log" 2>&1 || { tail -20 "$t/up.log"; echo "FAIL docker compose up"; exit 1; }
for _ in $(seq 1 20); do curl -fsS "http://127.0.0.1:$port/healthz" >/dev/null 2>&1 && break; sleep 1; done
curl -fsS "http://127.0.0.1:$port/healthz" >/dev/null 2>&1 || { docker compose -f compose.local.yml logs --tail 5; echo "FAIL the server does not answer"; exit 1; }
[ -s data/notehop.db ] || { echo "FAIL no database in the data folder"; exit 1; }
[ "$(stat -c %u data/notehop.db 2>/dev/null || stat -f %u data/notehop.db)" = "$(id -u)" ] || { echo "FAIL the database belongs to somebody else"; exit 1; }
echo "PASS a fresh install with Docker answers and keeps its database in the data folder"
