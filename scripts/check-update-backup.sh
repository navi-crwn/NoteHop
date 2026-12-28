#!/usr/bin/env bash
# update.sh must stop when the copy of the database fails, before anything is changed, and a plain copy must take the
# -wal file along. Runs in a temporary folder with stand-ins for git, go and sqlite3.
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
exit $bad
