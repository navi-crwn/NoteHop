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
  stub docker 'case "$*" in *" backup "*) for f; do last="$f"; done; d="$(sed -n "s#.*\"\(.*\):/data\".*#\1#p" compose.local.yml)"; cp "$d/notehop.db" "$d${last#/data}";; esac; exit 0'
  stub php 'echo "$*" >>"'"$tmp"'/php"; case "$*" in *"list --raw"*) echo "hop:app-add x";; *hop:app-add*) echo '"$newsecret"';; esac'
  cp "${INSTALL_SH:-$root/install.sh}" "$app/install.sh"; cp "$root/go.mod" "$app/"
  printf 'APP_URL=http://localhost:28930\n' >"$hub/.env"; : >"$hub/artisan"; rm -f "$tmp/damaged" "$tmp/started"
}
# sqlite3 is left out, so that the program itself makes the copies
mkdir "$tmp/sys"; for c in $(ls /usr/bin /bin | sort -u); do [ "$c" = sqlite3 ] || [ "$c" = systemctl ] || ln -s "$(PATH=/usr/bin:/bin command -v "$c")" "$tmp/sys/$c" 2>/dev/null || true; done
inst() { rc=0; (cd "$app" && env -i HOME="$tmp" PATH="$tmp/bin:$tmp/sys" PHP_BIN=php bash ./install.sh --yes --no-star "$@" </dev/null) >"$tmp/log" 2>&1 || rc=$?; }
all() { [ "$rc" = 0 ] || { echo 0; return; }; for l in "$@"; do grep -qxF -- "$l" "$app/.env" || { echo "missing: $l" >>"$tmp/log"; echo 0; return; }; done; echo 1; }
same() { [ "$rc" = 0 ] && is cmp "$tmp/before" "$app/.env" || echo 0; }
keep() { cp "$app/.env" "$tmp/before"; rm -f "$tmp/php"; }
join="--hub existing --hub-dir $hub"

for run in foreground systemd docker; do
  fresh; inst $join --run $run --port 28931 --name 'Bob'\''s "best" $notes & `co`'
  if [ $run = docker ]; then db=/data/notehop.db addr=:8080; else db="\"$app/data/notehop.db\"" addr=127.0.0.1:28931; fi
  check "$run: first install" "$(all "NOTEHOP_ADDR=$addr" "NOTEHOP_DB=$db" NOTEHOP_BASE_URL=http://localhost:28931 NOTEHOP_SSO_URL=http://localhost:28930 "NOTEHOP_SSO_SECRET=$newsecret" "HOP_HUB_DIR=$hub")"
  if [ $run != docker ]; then
    check "$run: a name with quotes, a dollar sign and an ampersand reaches the program" "$(is grep -qxF "Bob's \"best\" \$notes & \`co\`|127.0.0.1:28931|$app/data/notehop.db" "$tmp/started")"
  fi
  echo notes >"$app/data/notehop.db"; echo 'NOTEHOP_CONTACT=me@example.test' >>"$app/.env"
  keep; cp "$app/compose.local.yml" "$tmp/compose" 2>/dev/null || true
  for again in "" "$join --run $run --port 28931"; do
    inst $again
    [ -n "$again" ] && how="the same answers" || how="no options"
    check "$run: again with $how: .env stays as it was" "$(same)"
    check "$run:   and no second hub" "$([ ! -e "$tmp/cloned" ] && [ ! -e "$tmp/hel-hub" ] && echo 1 || echo 0)"
    check "$run:   and the notes are there, with a copy" "$([ "$(cat "$app/data/notehop.db")" = notes ] && is grep -qx notes "$app"/backups/notehop-*.db || echo 0)"
    [ $run != docker ] || check "docker:   and compose.local.yml has the same folder and port" "$(is cmp "$tmp/compose" "$app/compose.local.yml")"
    [ $run != systemd ] || check "systemd:   and it still is a service" "$(is grep -q 'systemctl restart notehop' "$tmp/log")"
  done
  inst --port 28941
  check "$run: --port moves the server and its address" "$([ "$(all NOTEHOP_BASE_URL=http://localhost:28941)" = 1 ] && if [ $run = docker ]; then is grep -qF '"127.0.0.1:28941:8080"' "$app/compose.local.yml"; else is grep -qx NOTEHOP_ADDR=127.0.0.1:28941 "$app/.env"; fi || echo 0)"
  cp "$app/.env" "$tmp/before"; inst --data "$tmp/other"
  check "$run: --data with an empty folder: stops, nothing changed" "$([ "$rc" = 1 ] && cmp -s "$tmp/before" "$app/.env" && is grep -q 'would start empty' "$tmp/log" || echo 0)"
  touch "$tmp/damaged"; [ $run != docker ] || stub docker 'case "$*" in *" backup "*) exit 1;; esac'
  inst; check "$run: the database cannot be copied: stops" "$([ "$rc" = 1 ] && cmp -s "$tmp/before" "$app/.env" && is grep -q 'could not be copied' "$tmp/log" || echo 0)"
done

for run in foreground docker; do   # the disk with the notes: its folder is gone, or only the empty place it is connected to is there
  fresh; rm -rf "$tmp/disk" "$tmp/away"; mkdir -p "$tmp/disk/nh"; inst $join --run $run --port 28931 --data "$tmp/disk/nh"; echo notes >"$tmp/disk/nh/notehop.db"
  cp "$app/.env" "$tmp/before"; mv "$tmp/disk" "$tmp/away"; inst
  check "$run: the disk with the notes is not connected: stops, no empty database" "$([ "$rc" = 1 ] && [ ! -e "$tmp/disk" ] && cmp -s "$tmp/before" "$app/.env" && is grep -q 'is not connected' "$tmp/log" || echo 0)"
  mkdir -p "$tmp/disk/nh"; inst
  check "$run:   the same with its empty folder" "$([ "$rc" = 1 ] && [ ! -e "$tmp/disk/nh/notehop.db" ] && is grep -q 'is not connected' "$tmp/log" || echo 0)"
  rm -r "$tmp/disk"; mv "$tmp/away" "$tmp/disk"; inst; check "$run:   connected again: goes on" "$(same)"
done

fresh; inst $join --run docker --port 28931; echo notes >"$app/data/notehop.db"; inst --run foreground
check "from Docker to the foreground: the same database, and update.sh does not go on with Docker" "$([ "$(all "NOTEHOP_DB=\"$app/data/notehop.db\"" NOTEHOP_ADDR=127.0.0.1:28931)" = 1 ] && [ ! -e "$app/compose.local.yml" ] && echo 1 || echo 0)"

sed "s/^NOTEHOP_SITE=.*/NOTEHOP_SITE=Bob's \\& co/" "$app/.env" >"$tmp/before"; cp "$tmp/before" "$app/.env"; inst
check "a name that an older installer wrote without quotes: repaired, and it starts" "$([ "$(all "NOTEHOP_SITE=\"Bob's & co\"")" = 1 ] && is grep -q "^Bob's & co|" "$tmp/started" || echo 0)"

fresh; mkdir "$tmp/other"; echo notes >"$tmp/other/mine.db"
cat >"$app/.env" <<ENV
NOTEHOP_ADDR=0.0.0.0:28931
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
# The first time, from a script that was only downloaded, into a folder that is empty or not there yet
for d in empty new; do
  fresh; rm -rf "$tmp/dl" "$tmp/$d"; mkdir "$tmp/dl"; cp "$app/install.sh" "$tmp/dl/"; [ $d = new ] || mkdir "$tmp/$d"
  stub git 'case "$*" in *clone*) for to; do :; done; mkdir -p "$to/deploy"; cp "'"$app"'/go.mod" "$to/"; exit;; esac; echo v1'
  rc=0; (cd "$tmp/dl" && env -i HOME="$tmp" PATH="$tmp/bin:$tmp/sys" PHP_BIN=php bash ./install.sh --yes --no-star $join --run foreground --port 28931 --dir "$tmp/$d" </dev/null) >"$tmp/log" 2>&1 || rc=$?
  check "a first install, into a folder that is $d" "$([ "$rc" = 0 ] && grep -qxF "NOTEHOP_SSO_SECRET=$newsecret" "$tmp/$d/.env" && is grep -qxF "NOTEHOP_DB=$tmp/$d/data/notehop.db" "$tmp/$d/.env" || echo 0)"
done
for f in install.sh update.sh uninstall.sh; do
  { echo 'set -eu; set -o pipefail; die() { echo "$*" >&2; exit 1; }'; sed -n '/^get_env() {/,/}$/p' "$root/$f"; echo 'v="$(get_env "$1" KEY)"; echo "[$v]"'; } >"$tmp/get.sh"
  check "$f: a settings file that is not there gives nothing, and the script goes on" "$([ "$(bash "$tmp/get.sh" "$tmp/no/.env" 2>&1)" = '[]' ] && echo 1 || echo 0)"
done
# A sentence about a setting is not the setting, and a value comes back as it was written
for f in install.sh update.sh uninstall.sh; do
  { echo 'set -eu; set -o pipefail; _ENV_TMP=""; die() { echo "$*" >&2; exit 1; }'; sed -n '/^cleanup_env_tmp() /p; /^set_env() {/,/^}/p; /^get_env() {/,/^}/p' "$root/$f"
    echo 'set_env "$1" KEY "$2"; get_env "$1" KEY'; } >"$tmp/set.sh"
  printf '# KEY=off goes without it\nKEY=true\nOTHER=1\n' >"$tmp/set.env"; out="$(bash "$tmp/set.sh" "$tmp/set.env" false 2>&1)" || true
  check "$f: a new value goes to the line in use, not over the comment above it" "$([ "$out" = false ] && [ "$(cat "$tmp/set.env")" = "$(printf '# KEY=off goes without it\nKEY=false\nOTHER=1')" ] && echo 1 || echo 0)"
  printf 'A=1\n#KEY=example\nB=2\n' >"$tmp/set.env"; out="$(bash "$tmp/set.sh" "$tmp/set.env" 'a "b" \n $c' 2>&1)" || true
  check "$f:   a setting that is only there behind a # is switched on in its place" "$([ "$out" = 'a "b" \n $c' ] && [ "$(sed -n '1p;3p' "$tmp/set.env" | tr '\n' ' ')" = 'A=1 B=2 ' ] && [ "$(. "$tmp/set.env"; echo "$KEY")" = "$out" ] && echo 1 || echo 0)"
done
if [ "$(id -u)" != 0 ]; then
  fresh; chmod 000 "$hub/.env"; inst $join --run foreground --port 28931; chmod 600 "$hub/.env"
  check "the hub's .env belongs to another user: says so and stops" "$([ "$rc" != 0 ] && is grep -q 'hub/.env cannot be read' "$tmp/log" || echo 0)"
fi
# The commands it prints are copied by hand: they have to work in "my notes" as well
goes() { eval "set -- $1"; [ "$1" = cd ] && [ "$2" = "$app" ] && [ "$3" = then ] && echo 1 || echo 0; }
fresh; inst $join --run foreground --port 28931; line="$(sed -n 's/.*Start it:[^c]*//p' "$tmp/log")"
check "the printed command to start it works in a folder with a space" "$(goes "${line/&&/then}")"
inst --run docker; line="$(sed -n 's/.*Start it:[^c]*//p' "$tmp/log")"; check "  in Docker too" "$(goes "${line/&&/then}")"
inst --run foreground; line="$(sed -n 's/.*Stop that one:  //p' "$tmp/log")"; check "  and the one that stops the old container" "$(goes "${line/&&/then}")"
inst --run systemd; line="$(sed -n 's/^ *sudo cp \(.*\) .etc.systemd.*/\1/p' "$tmp/log")"; eval "set -- ${line:-none}"
check "  and the one that installs the service" "$([ $# = 1 ] && [ "$1" = "$app/deploy/generated/notehop.service" ] && echo 1 || echo 0)"
check "  and the service starts the program in that folder" "$(is grep -qxF "ExecStart=\"$app/bin/notehop\"" "$app/deploy/generated/notehop.service")"
# A hub with many commands: the list is longer than what fits between two programs at once
fresh; stub php 'case "$*" in *"list --raw"*) echo "hop:app-add x"; i=0; while [ $i -lt 6000 ]; do echo "some:other-command-$i  does something else"; i=$((i+1)); done;; *hop:app-add*) echo '"$newsecret"';; esac'
inst $join --run foreground --port 28931
check "a hub with a long list of commands is not called too old" "$(all "NOTEHOP_SSO_SECRET=$newsecret")"
# The port answers, but it is not the new program that does
fresh; stub go 'case "$1" in env) echo go9.9; exit;; esac; printf "#!/bin/sh\necho address already in use; exit 1\n" >bin/notehop; chmod +x bin/notehop'
inst $join --run foreground --port 28931
check "another program answers on the port while the new one cannot start: says so" "$([ "$rc" = 1 ] && ! grep -q 'started and answered' "$tmp/log" && is grep -q 'address already in use' "$tmp/log" || echo 0)"
for o in --port --hub-url --data --name; do fresh; inst $o; check "$o without a value: says so and stops" "$([ "$rc" = 2 ] && is grep -q -- "$o needs a value" "$tmp/log" || echo 0)"; done
exit $bad
