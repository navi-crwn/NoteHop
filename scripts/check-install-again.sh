#!/usr/bin/env bash
# install.sh run again over an install: hub, name, address, port, data and database, keys and the way it runs stay,
# unless an option says otherwise, and NoteHop never starts empty next to a database that is there.
# Runs in a temporary folder with stand-ins for go, git, php, docker and curl: nothing is downloaded, no hub is asked.
#   ./scripts/check-install-again.sh        (VERBOSE=1 shows the output of what failed; INSTALL_SH=file tries another one)
set -eu
root="$(cd "$(dirname "$0")/.." && pwd)"; tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT; bad=0
check() { if [ "$2" = 1 ]; then echo "PASS $1"; else echo "FAIL $1"; [ -z "${VERBOSE:-}" ] || sed 's/^/     | /' "$tmp/log"; bad=1; fi; }
is() { if "$@" >/dev/null 2>&1; then echo 1; else echo 0; fi; }
stub() { printf '#!/bin/sh\n%s\n' "$2" >"$tmp/bin/$1"; chmod +x "$tmp/bin/$1"; }
app="$tmp/my notes"; hub="$tmp/hub"; secret=0123456789012345678901234567890123456789; newsecret=abcdefghijabcdefghijabcdefghijabcdefghij

fresh() {   # a clone, a hub in $hub, and stand-ins for the programs
  chmod -R u+w "$tmp"; rm -rf "$app" "$hub" "$tmp/bin" "$tmp/hel-hub" "$tmp/other"; mkdir -p "$tmp/bin" "$app/deploy" "$hub"; rm -f "$tmp/cloned" "$tmp/php"
  stub curl :
  stub git 'case "$*" in *clone*) echo "$*" >>"'"$tmp"'/cloned"; exit 1;; esac; echo v1'
  # "go build -o bin/notehop" makes a stand-in that can copy a database; started, it says which settings it got
  stub go 'case "$1" in env) echo go9.9; exit;; esac
cat >bin/notehop <<"APP"
#!/bin/sh
if [ "$1" = backup ]; then [ ! -e "'"$tmp"'/damaged" ] && cp "$3" "$4"; exit; fi
echo "$NOTEHOP_SITE|$NOTEHOP_ADDR|$NOTEHOP_DB" >"'"$tmp"'/started"
[ -f "$NOTEHOP_DB" ] || echo new >"$NOTEHOP_DB"; sleep 2
APP
chmod +x bin/notehop'
  stub docker 'case "$*" in *" backup "*) for f; do last="$f"; done; cp "'"$app"'/data/notehop.db" "'"$app"'$last";; esac; exit 0'
  stub php 'echo "$*" >>"'"$tmp"'/php"; case "$*" in *"list --raw"*) echo "hop:app-add x";; *hop:app-add*) echo '"$newsecret"';; esac'
  cp "${INSTALL_SH:-$root/install.sh}" "$app/install.sh"; cp "$root/go.mod" "$app/"
  printf 'APP_URL=http://localhost:18930\n' >"$hub/.env"; : >"$hub/artisan"; rm -f "$tmp/damaged" "$tmp/started"
}
# sqlite3 is left out, so that the program itself makes the copies
mkdir "$tmp/sys"; for c in $(ls /usr/bin /bin | sort -u); do [ "$c" = sqlite3 ] || [ "$c" = systemctl ] || ln -s "$(PATH=/usr/bin:/bin command -v "$c")" "$tmp/sys/$c" 2>/dev/null || true; done
inst() { rc=0; (cd "$app" && env -i HOME="$tmp" PATH="$tmp/bin:$tmp/sys" PHP_BIN=php bash ./install.sh --yes --no-star "$@" </dev/null) >"$tmp/log" 2>&1 || rc=$?; }
all() { [ "$rc" = 0 ] || { echo 0; return; }; for l in "$@"; do grep -qxF -- "$l" "$app/.env" || { echo "missing: $l" >>"$tmp/log"; echo 0; return; }; done; echo 1; }
same() { [ "$rc" = 0 ] && is cmp "$tmp/before" "$app/.env" || echo 0; }
keep() { cp "$app/.env" "$tmp/before"; rm -f "$tmp/php"; }
join="--hub existing --hub-dir $hub"

for run in foreground systemd docker; do
  fresh; inst $join --run $run --port 18931 --name 'Bob'\''s "best" $notes & `co`'
  if [ $run = docker ]; then db=/data/notehop.db addr=:8080; else db="\"$app/data/notehop.db\"" addr=127.0.0.1:18931; fi
  check "$run: first install" "$(all "NOTEHOP_ADDR=$addr" "NOTEHOP_DB=$db" NOTEHOP_BASE_URL=http://localhost:18931 NOTEHOP_SSO_URL=http://localhost:18930 "NOTEHOP_SSO_SECRET=$newsecret" "HOP_HUB_DIR=$hub")"
  if [ $run != docker ]; then
    check "$run: a name with quotes, a dollar sign and an ampersand reaches the program" "$(is grep -qxF "Bob's \"best\" \$notes & \`co\`|127.0.0.1:18931|$app/data/notehop.db" "$tmp/started")"
  fi
  echo notes >"$app/data/notehop.db"; echo 'NOTEHOP_CONTACT=me@example.test' >>"$app/.env"
  keep; cp "$app/compose.local.yml" "$tmp/compose" 2>/dev/null || true
  for again in "" "$join --run $run --port 18931"; do
    inst $again
    [ -n "$again" ] && how="the same answers" || how="no options"
    check "$run: again with $how: .env stays as it was" "$(same)"
    check "$run:   and no second hub" "$([ ! -e "$tmp/cloned" ] && [ ! -e "$tmp/hel-hub" ] && echo 1 || echo 0)"
    check "$run:   and the notes are there, with a copy" "$([ "$(cat "$app/data/notehop.db")" = notes ] && is grep -qx notes "$app"/backups/notehop-*.db || echo 0)"
    [ $run != docker ] || check "docker:   and compose.local.yml has the same folder and port" "$(is cmp "$tmp/compose" "$app/compose.local.yml")"
    [ $run != systemd ] || check "systemd:   and it still is a service" "$(is grep -q 'systemctl restart notehop' "$tmp/log")"
  done
  inst --port 18941
  check "$run: --port moves the server and its address" "$([ "$(all NOTEHOP_BASE_URL=http://localhost:18941)" = 1 ] && if [ $run = docker ]; then is grep -qF '"127.0.0.1:18941:8080"' "$app/compose.local.yml"; else is grep -qx NOTEHOP_ADDR=127.0.0.1:18941 "$app/.env"; fi || echo 0)"
  cp "$app/.env" "$tmp/before"; inst --data "$tmp/other"
  check "$run: --data with an empty folder: stops, nothing changed" "$([ "$rc" = 1 ] && cmp -s "$tmp/before" "$app/.env" && is grep -q 'would start empty' "$tmp/log" || echo 0)"
  touch "$tmp/damaged"; [ $run != docker ] || stub docker 'case "$*" in *" backup "*) exit 1;; esac'
  inst; check "$run: the database cannot be copied: stops" "$([ "$rc" = 1 ] && cmp -s "$tmp/before" "$app/.env" && is grep -q 'could not be copied' "$tmp/log" || echo 0)"
done

fresh; inst $join --run docker --port 18931; echo notes >"$app/data/notehop.db"; inst --run foreground
check "from Docker to the foreground: the same database, and update.sh does not go on with Docker" "$([ "$(all "NOTEHOP_DB=\"$app/data/notehop.db\"" NOTEHOP_ADDR=127.0.0.1:18931)" = 1 ] && [ ! -e "$app/compose.local.yml" ] && echo 1 || echo 0)"

sed "s/^NOTEHOP_SITE=.*/NOTEHOP_SITE=Bob's \\& co/" "$app/.env" >"$tmp/before"; cp "$tmp/before" "$app/.env"; inst
check "a name that an older installer wrote without quotes: repaired, and it starts" "$([ "$(all "NOTEHOP_SITE=\"Bob's & co\"")" = 1 ] && is grep -q "^Bob's & co|" "$tmp/started" || echo 0)"

fresh; mkdir "$tmp/other"; echo notes >"$tmp/other/mine.db"
cat >"$app/.env" <<ENV
NOTEHOP_ADDR=0.0.0.0:18931
NOTEHOP_DB=../other/mine.db
NOTEHOP_BASE_URL=https://notes.example.test
NOTEHOP_SITE='My notes'
NOTEHOP_TRUST_PROXY=0
NOTEHOP_SSO_URL=https://hub.example.test
NOTEHOP_SSO_SECRET=$secret
NOTEHOP_SSO_NAME="Our login"
NOTEHOP_SSO_CLIENT=mine
ENV
keep; inst
check "a hub on another computer, and settings made by hand: kept" "$([ "$rc" = 0 ] && [ ! -e "$tmp/cloned" ] && is sh -c "grep -v '^HOP_HUB_DIR=' '$app/.env' | cmp - '$tmp/before'" || echo 0)"

fresh; printf 'NOTEHOP_DB=/data/notehop.db\nNOTEHOP_SSO_URL=https://hub.example.test\nNOTEHOP_SSO_SECRET=%s\n' $secret >"$app/.env"; printf 'services:\n  notehop:\n    volumes:\n      - notes:/data\nvolumes:\n  notes:\n' >"$app/compose.local.yml"; inst
check "Docker with a volume instead of a folder: stops instead of starting empty" "$([ "$rc" = 1 ] && is grep -q 'does not say which folder' "$tmp/log" || echo 0)"
for o in --port --hub-url --data --name; do fresh; inst $o; check "$o without a value: says so and stops" "$([ "$rc" = 2 ] && is grep -q -- "$o needs a value" "$tmp/log" || echo 0)"; done
exit $bad
