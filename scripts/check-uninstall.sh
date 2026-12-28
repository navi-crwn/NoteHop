#!/usr/bin/env bash
# uninstall.sh removes what NoteHop made and nothing else, also with --purge and a database on a disk full of other
# things, and the commands it prints work in a folder with a space. Runs in a temporary folder.
#   ./scripts/check-uninstall.sh        (VERBOSE=1 shows the output of what failed; UNINSTALL_SH=file tries another one)
set -eu
root="$(cd "$(dirname "$0")/.." && pwd)"; tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT; bad=0
check() { if [ "$2" = 1 ]; then echo "PASS $1"; else echo "FAIL $1"; [ -z "${VERBOSE:-}" ] || sed 's/^/     | /' "$tmp/log"; bad=1; fi; }
app="$tmp/my notes"; disk="$tmp/my disk"
mkdir "$tmp/bin"; for c in docker systemctl; do printf '#!/bin/sh\nexit 0\n' >"$tmp/bin/$c"; chmod +x "$tmp/bin/$c"; done

fresh() {   # fresh SETTING: an install with that database setting, and files of somebody else in every folder
  rm -rf "$app" "$disk" "$tmp/other"; mkdir -p "$app/bin" "$app/backups" "$app/deploy/generated" "$app/data" "$disk/photos" "$tmp/other"
  cp "${UNINSTALL_SH:-$root/uninstall.sh}" "$app/uninstall.sh"; cp "$root/go.mod" "$app/"
  printf 'NOTEHOP_SITE="My notes"\nNOTEHOP_ADDR=127.0.0.1:1\n%s\n' "$1" >"$app/.env"
  touch "$app/.env.backup-20260101000000" "$app/start.sh" "$app/bin/notehop" "$app/compose.local.yml.old" "$app/deploy/generated/notehop.service" \
    "$app/backups/notehop-20260101-000000.db" "$app/backups/notehop-before-hub-20260101-000000.db" "$disk/photos/cat.jpg" "$disk/letter.txt"
}
run() { rc=0; (cd "$tmp" && env -i HOME="${home:-$tmp/home}" PATH="$tmp/bin:/usr/bin:/bin" bash "$app/uninstall.sh" "$@" </dev/null) >"$tmp/log" 2>&1 || rc=$?; }
gone() { for f in "$@"; do if [ -e "$f" ]; then echo "still there: $f" >>"$tmp/log"; echo 0; return; fi; done; echo 1; }
here() { for f in "$@"; do if [ ! -e "$f" ]; then echo "gone: $f" >>"$tmp/log"; echo 0; return; fi; done; echo 1; }
both() { [ "$rc" = 0 ] && [ "$1" = 1 ] && [ "$2" = 1 ] && echo 1 || echo 0; }
said() { if grep -qF -- "$1" "$tmp/log"; then echo 1; else echo "not said: $1" >>"$tmp/log"; echo 0; fi; }
db() { for e in "" -wal -shm; do echo x >"$1$e"; done; touch "$(dirname "$1")/ssh_host_ed25519_key"; }

fresh "NOTEHOP_DB=\"$disk/notehop.db\""; db "$disk/notehop.db"; run --yes
check "without --purge: the program goes, the data stays" "$(both "$(gone "$app/bin" "$app/start.sh" "$app/deploy/generated" "$app/compose.local.yml.old")" "$(here "$app/.env" "$disk/notehop.db" "$app/backups/notehop-20260101-000000.db" "$disk/letter.txt")")"
check "  and no command that would delete the notes" "$(grep -q 'rm -rf' "$tmp/log" && echo 0 || echo 1)"

fresh "NOTEHOP_DB=\"$disk/notehop.db\""; db "$disk/notehop.db"; run --purge --yes --dry-run
check "--dry-run removes nothing" "$(both 1 "$(here "$app/.env" "$app/bin/notehop" "$disk/notehop.db" "$app/backups/notehop-20260101-000000.db")")"
run --purge </dev/null; check "--purge without an answer removes nothing" "$(both "$(said 'Nothing was changed.')" "$(here "$app/.env" "$disk/notehop.db")")"

touch "$app/bin/mine" "$app/deploy/generated/mine.conf" "$app/backups/mine.zip"; run --purge --yes
check "--purge, the database on a disk with other things: only NoteHop's files go" "$(both "$(gone "$app/.env" "$app/.env.backup-20260101000000" "$disk/notehop.db" "$disk/notehop.db-wal" "$disk/notehop.db-shm" "$disk/ssh_host_ed25519_key" "$app/backups/notehop-20260101-000000.db" "$app/backups/notehop-before-hub-20260101-000000.db")" "$(here "$disk/photos/cat.jpg" "$disk/letter.txt")")"
check "  also in its own folders" "$(here "$app/bin/mine" "$app/deploy/generated/mine.conf" "$app/backups/mine.zip")"
check "  and what stays is named" "$([ "$(said "$disk stays, with what is not NoteHop's: letter.txt, photos")" = 1 ] && [ "$(said 'mine.zip')" = 1 ] && echo 1 || echo 0)"
check "  the question names the files that go" "$([ "$(sed '/== Done/,$d; /Removed/d' "$tmp/log" | grep -cF -e "  $disk/notehop.db" -e '  .env' -e '  bin/notehop')" -ge 5 ] && echo 1 || echo 0)"

fresh "NOTEHOP_DB=\"$app/data/notehop.db\""; db "$app/data/notehop.db"; run --purge --yes
check "--purge, the usual folder: it goes too, as it is empty" "$(both "$(gone "$app/data" "$app/backups" "$app/bin" "$app/.env")" "$(here "$app/go.mod")")"
line="$(sed -n 's/.*when you are sure: *//p' "$tmp/log")"; eval "set -- ${line:-none}"
check "  the printed command names this folder and no other" "$([ "$*" = "rm -rf $app" ] && [ $# = 3 ] && echo 1 || echo 0)"

printf '#!/bin/sh\necho "notehop.service enabled"; i=0; while [ $i -lt 6000 ]; do echo "some-other-$i.service enabled"; i=$((i+1)); done\n' >"$tmp/bin/systemctl"
fresh NOTEHOP_DB=notes.db; run --yes; check "a service among many others: says how to remove it" "$(said 'A systemd service named notehop is installed')"
printf '#!/bin/sh\nexit 0\n' >"$tmp/bin/systemctl"

fresh NOTEHOP_DB=../other/mine.db; db "$tmp/other/mine.db"; touch "$tmp/other/keep"; run --purge --yes
check "a relative setting" "$(both "$(gone "$tmp/other/mine.db" "$tmp/other/mine.db-wal")" "$(here "$tmp/other/keep")")"
fresh ""; db "$app/notehop.db"; echo mine >"$app/data/own.txt"; run --purge --yes
check "an empty setting: the database in the folder itself" "$(both "$(gone "$app/notehop.db" "$app/notehop.db-shm")" "$(here "$app/go.mod" "$app/data/own.txt")")"
fresh "NOTEHOP_DB=\"$disk\""; run --purge --yes
check "a setting that names a folder: the folder stays" "$(both 1 "$(here "$disk/photos/cat.jpg" "$disk/letter.txt")")"
fresh "NOTEHOP_DB=\"$tmp/other/notehop.db\""; run --purge --yes
check "the disk is not connected: its empty place stays, and it says that nothing was found" "$(both "$(said 'database was not found')" "$(here "$tmp/other")")"
fresh "NOTEHOP_DB=\"$tmp/other/notehop.db\""; db "$tmp/other/notehop.db"; home="$tmp/other" run --purge --yes
check "the database in the home folder: the folder stays" "$(both "$(gone "$tmp/other/notehop.db")" "$(here "$tmp/other")")"
exit $bad
