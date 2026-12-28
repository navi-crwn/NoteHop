#!/usr/bin/env bash
# update.sh must stop when the copy of the database fails, before anything is changed, and a plain copy must take the
# -wal file along. install.sh must do the same before an app joins a hub. Runs in a temporary folder with stand-ins for git, go and sqlite3.
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"; t="$(mktemp -d)"; trap 'rm -rf "$t"' EXIT; bad=0
check() { if eval "$2"; then echo "PASS $1"; else echo "FAIL $1"; bad=1; fi; }
run() { # $1 = what sqlite3 does (ok, fails, broken copy, missing); the rest = options
  local mode="$1"; shift
  rm -rf "$t/app" "$t/bin"; mkdir -p "$t/app/.git" "$t/app/data" "$t/bin"
  for c in bash env date mkdir chmod cp rm sed head grep cat dirname touch uname tr id ls printf tail awk sort wc mktemp; do ln -s "$(command -v $c)" "$t/bin/$c" 2>/dev/null; done
  cp "$root/update.sh" "$t/app/"; touch "$t/app/go.mod"; echo "NOTEHOP_DB=$t/app/data/notehop.db" >"$t/app/.env"; echo main >"$t/app/data/notehop.db"; echo late >"$t/app/data/notehop.db-wal"
  printf '#!/usr/bin/env bash\ncase "$1" in pull) touch "%s/app/pulled";; describe) echo v1;; esac\nexit 0\n' "$t" >"$t/bin/git"
  printf '#!/usr/bin/env bash\nexit 0\n' >"$t/bin/go"
  cat >"$t/bin/sqlite3" <<STUB
#!/usr/bin/env bash
case "\$2" in
  .backup*) [ $mode = fails ] && { echo "Error: database or disk is full" >&2; exit 1; }; f="\${2#.backup ?}"; echo copy >"\${f%?}" ;;
  *) [ $mode = broken ] && echo malformed || echo ok ;;
esac
STUB
  chmod +x "$t"/bin/git "$t"/bin/go "$t/bin/sqlite3"; [ "$mode" = missing ] && rm "$t/bin/sqlite3"
  (cd "$t/app" && PATH="$t/bin" bash ./update.sh --yes "$@" </dev/null >"$t/out" 2>&1); code=$?
}
run ok;            check "a good copy: updated"                          '[ $code = 0 ] && [ -f "$t/app/pulled" ] && ls "$t"/app/backups/*.db >/dev/null'
run fails;         check "the copy failed: stopped, nothing changed"     '[ $code != 0 ] && [ ! -f "$t/app/pulled" ]'
run broken;        check "the copy is damaged: stopped, nothing changed" '[ $code != 0 ] && [ ! -f "$t/app/pulled" ] && ! ls "$t"/app/backups/*.db 2>/dev/null'
run fails --no-backup; check "--no-backup goes on"                       '[ $code = 0 ] && [ -f "$t/app/pulled" ]'
run missing;       check "without sqlite3 the -wal file comes along"     '[ $code = 0 ] && ls "$t"/app/backups/*.db-wal >/dev/null'

# install.sh: the part that copies the database before joining a hub, on its own
join() { # $1 = what sqlite3 does
  run "$1" >/dev/null; rm -rf "$t/app/backups"
  { sed -n '/^hub_join_backup() {/,/^}/p' "$root/install.sh"
    echo 'have() { command -v "$1" >/dev/null; }; die() { echo "$1"; exit 1; }; ok() { :; }; get_env() { echo /data/notehop.db; }; JOINING=1; DRY=0; HOP_SLUG=notehop; DIR=.'
    sed -n '/^JOIN_DB=""; /,/^case "$JOIN_DB"/p' "$root/install.sh"; echo 'hub_join_backup; touch joined'; } >"$t/app/join.sh"
  printf 'services:\n  notehop:\n    volumes:\n      - "%s/app/data:/data"\n' "$t" >"$t/app/compose.local.yml"
  (cd "$t/app" && PATH="$t/bin" bash -e ./join.sh >"$t/out" 2>&1)
}
join ok;      check "joining a hub (docker): the database is copied"  '[ -f "$t/app/joined" ] && ls "$t"/app/backups/*.db >/dev/null'
join fails;   check "joining a hub: a failed copy stops it"            '[ ! -f "$t/app/joined" ]'
join broken;  check "joining a hub: a damaged copy stops it"           '[ ! -f "$t/app/joined" ]'
join missing; check "joining a hub: without sqlite3 the -wal file too" '[ -f "$t/app/joined" ] && ls "$t"/app/backups/*.db-wal >/dev/null'
exit $bad
