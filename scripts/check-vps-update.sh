#!/usr/bin/env bash
# deploy/install.sh must stop before it changes the program when the database cannot be copied. Runs a copy of the
# script in a temporary folder, with the system's folders moved there and stand-ins for systemctl, runuser and the like.
set -eu
root="$(cd "$(dirname "$0")/.." && pwd)"; t="$(mktemp -d)"; trap 'rm -rf "$t"' EXIT; bad=0
check() { if eval "$2"; then echo "PASS $1"; else echo "FAIL $1"; sed 's/^/     | /' "$t/out"; bad=1; fi; }
mkdir -p "$t/repo/deploy" "$t/bin" "$t/etc/systemd/system" "$t/usr/local/bin"; cp "$root"/deploy/* "$t/repo/deploy/"
sed -i.bak -e "s#/etc/#$t/etc/#g; s#/var/lib/#$t/var/lib/#g; s#/usr/local/#$t/usr/local/#g" "$t/repo/deploy/install.sh" "$t/repo/deploy/notehop.env.example"
stub() { printf '#!/bin/sh\n%s\n' "$2" >"$t/bin/$1"; chmod +x "$t/bin/$1"; }
stub systemctl 'echo "$*" >>"'"$t"'/systemctl"'; stub useradd :; stub chown :; stub curl :
stub id '[ "$1" = -u ] && echo 0; exit 0'
stub runuser 'while [ "$1" != -- ]; do shift; done; shift; exec "$@"'
stub install 'a=""; while [ $# -gt 0 ]; do case "$1" in -o|-g) shift 2;; *) a="$a \"$1\""; shift;; esac; done; eval "exec /usr/bin/install $a"'
prog() { printf '#!/bin/sh\n[ "$1" = backup ] && { [ -e "%s/full" ] && { echo "backup: disk full" >&2; exit 1; }; cp "$3" "$4"; exit; }\necho %s\n' "$t" "$1" >"$t/repo/notehop"; chmod +x "$t/repo/notehop"; }
run() { rm -f "$t/systemctl"; code=0; PATH="$t/bin:$PATH" DOMAIN=note.example.test sh "$t/repo/deploy/install.sh" ./notehop >"$t/out" 2>&1 || code=$?; }
now() { [ "$("$t/usr/local/bin/notehop")" = "$1" ]; }
prog one; run;            check "first install" '[ $code = 0 ] && now one && grep -q "enable --now notehop" "$t/systemctl"'
echo notes >"$t/var/lib/notehop/notehop.db"
prog two; run;            check "again: updated, with a copy of the database" '[ $code = 0 ] && now two && grep -qx notes "$t"/var/lib/notehop/backups/*.db'
prog three; touch "$t/full"; run; check "the copy failed: stopped, the program and the service stay" '[ $code != 0 ] && now two && [ ! -e "$t/systemctl" ] && grep -q "nothing was updated" "$t/out"'
mkdir "$t/data"; echo mine >"$t/data/n.db"; echo "NOTEHOP_DB=$t/data/n.db" >>"$t/etc/notehop/notehop.env"; rm -rf "$t/full" "$t/var/lib/notehop/backups"
run;                      check "a database in another folder is copied too" '[ $code = 0 ] && now three && grep -qx mine "$t"/var/lib/notehop/backups/*.db'
exit $bad
