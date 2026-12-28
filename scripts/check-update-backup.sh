#!/usr/bin/env bash
# update.sh must stop when the copy of the database fails, before anything is changed, and a plain copy must take the
# -wal file along. install.sh must do the same before an app joins a hub. Runs in a temporary folder with stand-ins for git, go and sqlite3.
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"; t="$(mktemp -d)"; trap 'rm -rf "$t"' EXIT; bad=0
check() { if eval "$2"; then echo "PASS $1"; else echo "FAIL $1"; bad=1; [ -n "${VERBOSE:-}" ] && sed 's/^/     | /' "$t/out"; fi; }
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
  eval "${SETUP:-:}"
  (cd "$t/app" && PATH="$t/bin" bash ./update.sh --yes "$@" </dev/null >"$t/out" 2>&1); code=$?
}
run ok;            check "a good copy: updated"                          '[ $code = 0 ] && [ -f "$t/app/pulled" ] && ls "$t"/app/backups/*.db >/dev/null'
run fails;         check "the copy failed: stopped, nothing changed"     '[ $code != 0 ] && [ ! -f "$t/app/pulled" ]'
run broken;        check "the copy is damaged: stopped, nothing changed" '[ $code != 0 ] && [ ! -f "$t/app/pulled" ] && ! ls "$t"/app/backups/*.db 2>/dev/null'
run fails --no-backup; check "--no-backup goes on"                       '[ $code = 0 ] && [ -f "$t/app/pulled" ]'
run missing;       check "without sqlite3 the -wal file comes along"     '[ $code = 0 ] && ls "$t"/app/backups/*.db-wal >/dev/null'
prog='mkdir "$t/app/bin"; printf "#!/usr/bin/env bash\necho copied >\"\$4\"\nexit %s\n" >"$t/app/bin/notehop"; chmod +x "$t/app/bin/notehop"'
SETUP="${prog/'%s'/0}" run missing;  check "without sqlite3 the program makes the copy" '[ $code = 0 ] && grep -qx copied "$t"/app/backups/*.db'
SETUP="${prog/'%s'/1}" run missing;  check "  and when it says the database is damaged: stopped" '[ $code != 0 ] && [ ! -f "$t/app/pulled" ] && ! ls "$t"/app/backups/*.db 2>/dev/null'

# "Nothing to copy" only when there really is no database: with Docker .env has the path inside the container.
inside='echo NOTEHOP_DB=/data/notehop.db >"$t/app/.env"; printf "#!/usr/bin/env bash\nexit 0\n" >"$t/bin/docker"; chmod +x "$t/bin/docker"'
mount='printf "services:\n  notehop:\n    volumes:\n      - \"%s/app/data:/data\"\n" "$t" >"$t/app/compose.local.yml"'
stopped='[ $code != 0 ] && [ ! -f "$t/app/pulled" ] && grep -q "No database copy could be made" "$t/out"'
SETUP="$inside; $mount" run ok;                 check "docker: the database in the mounted folder is copied" '[ $code = 0 ] && ls "$t"/app/backups/*.db >/dev/null'
SETUP="$inside; echo services: >\$t/app/compose.local.yml" run ok; check "docker, compose.local.yml does not name the folder: stopped" "$stopped"
SETUP="$inside" run ok;                         check "docker, no compose.local.yml: stopped"                "$stopped"
SETUP="$inside" run ok --no-backup;             check "  and --no-backup goes on"                            '[ $code = 0 ] && [ -f "$t/app/pulled" ]'
SETUP="$inside; mkdir \$t/app/d; echo main >\$t/app/d/notehop.db; : >\$t/app/.env; printf '      - \"./d:/data\"\n' >\$t/app/compose.local.yml" run ok; check "docker, no path in .env and a folder within this one: copied" '[ $code = 0 ] && ls "$t"/app/backups/*.db >/dev/null'
SETUP='rm "$t"/app/data/*' run ok;              check "no database yet: says so and goes on"                 '[ $code = 0 ] && [ -f "$t/app/pulled" ] && grep -q "nothing to copy" "$t/out"'
SETUP="${prog/'%s'/0}; rm \$t/app/data/*" run ok; check "it has run here, and the database is gone (a disk that is not connected): stopped" "$stopped && grep -q 'not connected' \$t/out"
SETUP='rm "$t"/app/data/*; mkdir "$t/app/backups"; touch "$t/app/backups/notehop-1.db"' run ok; check "  the same when only its copies show that" "$stopped"
SETUP='rm -r "$t/app/data"' run ok;             check "the folder of the database is missing: stopped"       "$stopped"
SETUP='mv "$t"/app/data/* "$t/app/"; : >"$t/app/.env"' run ok; check "no path in .env: the default file is copied" '[ $code = 0 ] && ls "$t"/app/backups/*.db >/dev/null'

# install.sh: the part that copies the database before joining a hub, on its own
join() { # $1 = what sqlite3 does
  run "$1" >/dev/null; rm -rf "$t/app/backups"
  { sed -n '/^hub_join_backup() {/,/^}/p; /^copy_db() {/,/^}/p; /^find_db() {/,/^}/p; /^no_db_yet() /p' "$root/install.sh"
    echo 'have() { command -v "$1" >/dev/null; }; die() { echo "$1"; exit 1; }; ok() { :; }; say() { echo "$1"; }; warn() { :; }; get_env() { echo "${INENV-/data/notehop.db}"; }; APP=NoteHop; JOINING=1; DRY=0; HOP_SLUG=notehop; DIR=$PWD'
    grep '^find_db "\$DIR"; ' "$root/install.sh"; sed -n '/^JOIN_DB=""; /p' "$root/install.sh"; echo 'hub_join_backup; touch joined'; } >"$t/app/join.sh"
  printf 'services:\n  notehop:\n    volumes:\n      - "%s/app/data:/data"\n' "$t" >"$t/app/compose.local.yml"
  eval "${SETUP2:-:}"
  (cd "$t/app" && PATH="$t/bin" bash -e ./join.sh >"$t/out" 2>&1)
}
join ok;      check "joining a hub (docker): the database is copied"  '[ -f "$t/app/joined" ] && ls "$t"/app/backups/*.db >/dev/null'
join fails;   check "joining a hub: a failed copy stops it"            '[ ! -f "$t/app/joined" ]'
join broken;  check "joining a hub: a damaged copy stops it"           '[ ! -f "$t/app/joined" ]'
join missing; check "joining a hub: without sqlite3 the -wal file too" '[ -f "$t/app/joined" ] && ls "$t"/app/backups/*.db-wal >/dev/null'
nojoin='[ ! -f "$t/app/joined" ] && grep -q "did not join the hub" "$t/out"'
SETUP2='echo services: >"$t/app/compose.local.yml"' join ok; check "joining a hub: compose.local.yml does not name the folder: stopped" "$nojoin"
SETUP2='rm "$t/app/compose.local.yml"' join ok;              check "joining a hub: no compose.local.yml: stopped"                       "$nojoin"
SETUP2='rm "$t"/app/data/*' join ok;                         check "joining a hub: no database yet: says so and goes on"               '[ -f "$t/app/joined" ] && grep -q "nothing to copy" "$t/out"'
# the installer makes the copy before it writes the hub into .env
[ "$(grep -n '^hub_join_backup\b' "$root/install.sh" | grep -v '()' | head -1 | cut -d: -f1)" -lt "$(grep -n 'put NOTEHOP_SSO_URL' "$root/install.sh" | head -1 | cut -d: -f1)" ]; code=$?
check "joining a hub: the copy comes before the hub is written to .env" '[ $code = 0 ]'
# uninstall.sh ended without a word when the folder in Docker was not known
SETUP="$inside" run ok; cp "$root/uninstall.sh" "$t/app/"; (cd "$t/app" && PATH="$t/bin" bash ./uninstall.sh --yes --dry-run </dev/null >"$t/out" 2>&1); code=$?
check "uninstall, docker path and no compose.local.yml: goes on and says what stays" '[ $code = 0 ] && grep -q "Will keep:" "$t/out"'
export INENV=data/notehop.db
join ok;                                                     check "joining a hub: a path within the folder is found"                  '[ -f "$t/app/joined" ] && ls "$t"/app/backups/*.db >/dev/null'
exit $bad
