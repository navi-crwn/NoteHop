#!/usr/bin/env bash
# NoteHop: uninstall. Run it in the folder where it is installed. --help lists the options.
APP='NoteHop'; SLUG='notehop'; HOP_SLUG='notehop'; HUB_KEY='NOTEHOP_SSO_URL'; REPO='NoteHop'; PORT_DEFAULT=8085
# ---------------------------------------------------------------------------
# Shared helpers (the same in every HOP installer). Plain bash 3.2+, no extras.
# With pipefail a reader that stops early (grep -q, head) can make a good pipe fail: the writer is cut off. So the
# readers here read to the end.
# ---------------------------------------------------------------------------
set -eu
set -o pipefail

if [ -t 1 ]; then
  B=$'\033[1m'; D=$'\033[2m'; R=$'\033[31m'; G=$'\033[32m'; Y=$'\033[33m'; C=$'\033[36m'; Z=$'\033[0m'
else
  B=''; D=''; R=''; G=''; Y=''; C=''; Z=''
fi
say()  { printf '%s\n' "$*"; }
hdr()  { printf '\n%s== %s ==%s\n' "$B" "$*" "$Z"; }
ok()   { printf ' %s✓%s %s\n' "$G" "$Z" "$*"; }
warn() { printf ' %s!%s %s\n' "$Y" "$Z" "$*" >&2; }
bad()  { printf ' %s✗%s %s\n' "$R" "$Z" "$*" >&2; }
die()  { bad "$*"; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }
# A path inside a command that is printed for copying: "my notes" becomes my\ notes.
q()    { printf '%q' "$1"; }

YES=0; DRY=0; STAR=ask; INTERACTIVE=0
[ -t 0 ] && INTERACTIVE=1
# Run through "curl ... | bash": stdin is the script, so ask on the terminal instead.
claim_tty() {
  [ "$INTERACTIVE" = 1 ] && return 0
  case " $* " in *" --yes "*|*" -y "*) return 0 ;; esac
  if (: </dev/tty) 2>/dev/null; then exec </dev/tty; INTERACTIVE=1; fi
}

# ask VAR "Question" "default": skips the question when VAR is already set
# (by a flag or the environment), and takes the default with --yes.
ask() {
  local var="$1" q="$2" def="${3-}" cur reply
  eval "cur=\${$var-}"
  [ -n "$cur" ] && return 0
  if [ "$YES" = 1 ] || [ "$INTERACTIVE" = 0 ]; then eval "$var=\$def"; return 0; fi
  if [ -n "$def" ]; then printf ' %s?%s %s %s[%s]%s ' "$C" "$Z" "$q" "$D" "$def" "$Z"; else printf ' %s?%s %s ' "$C" "$Z" "$q"; fi
  IFS= read -r reply || reply=''
  eval "$var=\${reply:-\$def}"
}
# ask_secret VAR "Question": no echo; empty means "generate" or "skip" for the caller.
ask_secret() {
  local var="$1" q="$2" cur reply
  eval "cur=\${$var-}"
  [ -n "$cur" ] && return 0
  if [ "$YES" = 1 ] || [ "$INTERACTIVE" = 0 ]; then eval "$var=''"; return 0; fi
  printf ' %s?%s %s ' "$C" "$Z" "$q"
  IFS= read -rs reply || reply=''; printf '\n'
  eval "$var=\$reply"
}
# choose VAR "Question" default opt...: the answer is one of the options.
choose() {
  local var="$1" q="$2" def="$3" cur a ok_=0; shift 3
  eval "cur=\${$var-}"
  if [ -n "$cur" ]; then for a in "$@"; do [ "$a" = "$cur" ] && ok_=1; done; [ $ok_ = 1 ] && return 0; die "--$var: '$cur' is not one of: $*"; fi
  if [ "$YES" = 1 ] || [ "$INTERACTIVE" = 0 ]; then eval "$var=\$def"; return 0; fi
  while :; do
    ask _pick "$q ($*)" "$def"; a="$_pick"; _pick=''
    for ok_ in "$@"; do [ "$ok_" = "$a" ] && { eval "$var=\$a"; return 0; }; done
    warn "Please type one of: $*"
  done
}
# confirm "Question" y|n: true when the answer is yes.
confirm() {
  local q="$1" def="${2:-y}" reply hint='[Y/n]'
  [ "$def" = n ] && hint='[y/N]'
  if [ "$YES" = 1 ] || [ "$INTERACTIVE" = 0 ]; then [ "$def" = y ]; return; fi
  printf ' %s?%s %s %s%s%s ' "$C" "$Z" "$q" "$D" "$hint" "$Z"
  IFS= read -r reply || reply=''
  case "${reply:-$def}" in y|Y|yes|YES|Yes) return 0 ;; *) return 1 ;; esac
}
# proceed "Question": like confirm (default no), but --yes means yes. For steps the person asked for by name.
proceed() { [ "$YES" = 1 ] && return 0; confirm "$1" n; }
rand_hex() { if have openssl; then openssl rand -hex "$1"; else od -An -N"$1" -tx1 /dev/urandom | tr -d ' \n'; fi; }

# set_env FILE KEY VALUE: replace "KEY=", else "#KEY=", else append. A line in use comes before one behind a #: that one
# can be a sentence about the setting. (A real tab in the pattern: older versions of mawk do not know [[:space:]].)
# start.sh lets the shell read the file, so every value with a character that means something there is quoted. The new content is built in a temporary file next to FILE (same
# owner, group and mode) and moved over it: if anything fails, the old file is still there untouched.
_ENV_TMP=''
cleanup_env_tmp() { [ -n "$_ENV_TMP" ] && rm -f "$_ENV_TMP"; _ENV_TMP=''; return 0; }
set_env() {
  local f="$1" k="$2" v="$3" p
  case "$v" in *[!A-Za-z0-9_./:@%+,=-]*|'') v="\"$(printf '%s' "$v" | sed 's/[\\"$`]/\\&/g')\"" ;; esac
  _ENV_TMP="$(umask 077; mktemp "$f.XXXXXX")" || return 1
  # cp -p carries over mode and group (and the owner when allowed); its content is replaced next
  if [ -f "$f" ]; then cp -p "$f" "$_ENV_TMP" 2>/dev/null || chmod 600 "$_ENV_TMP"; fi
  p="^#?[ "$'\t'"]*${k}="; if grep -q "^${k}=" "$f" 2>/dev/null; then p="^${k}="; fi
  if grep -qE "$p" "$f" 2>/dev/null; then
    # through the environment: awk -v would take the backslashes out of the value
    V="$v" P="$p" awk -v k="$k" 'BEGIN{d=0} { if (!d && $0 ~ ENVIRON["P"]) { print k "=" ENVIRON["V"]; d=1 } else print }' "$f" >"$_ENV_TMP" || { cleanup_env_tmp; return 1; }
  else
    { cat "$f" 2>/dev/null || true; printf '%s=%s\n' "$k" "$v"; } >"$_ENV_TMP" || { cleanup_env_tmp; return 1; }
  fi
  mv -f "$_ENV_TMP" "$f" || { cleanup_env_tmp; return 1; }
  _ENV_TMP=''
}
# get_env FILE KEY: the reverse of set_env. Empty when there is no such file or key; a file that cannot be read stops
# with a message (under set -e and pipefail the failed sed would end the script without a word).
get_env() {
  [ -f "$1" ] || return 0
  [ -r "$1" ] || die "$1 cannot be read by the user $(id -un). Run this as the user it belongs to."
  sed -n "/^$2=/{s///p;q;}" "$1" 2>/dev/null | sed -e "s/^'\(.*\)'\$/\1/" -e '/^"/!b' -e 's/^"//; s/"$//; s/\\\(["$\\`]\)/\1/g'
}

port_free() {
  (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null && return 1   # somebody answers; lsof does not show what other users run
  if have lsof; then ! lsof -nP -iTCP:"$1" -sTCP:LISTEN >/dev/null 2>&1
  elif have ss; then ! ss -ltn "sport = :$1" 2>/dev/null | grep LISTEN >/dev/null
  else ! (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; fi
}
free_port() { local p="$1"; while ! port_free "$p"; do p=$((p + 1)); done; echo "$p"; }
disk_free_mb() { df -Pm "${1:-.}" 2>/dev/null | awk 'NR==2{print $4}'; }
version_ge() { [ "$(printf '%s\n%s\n' "$2" "$1" | sort -V | head -1)" = "$2" ]; }  # version_ge HAVE NEED
open_url() { if have open; then open "$1" >/dev/null 2>&1 || true; elif have xdg-open; then xdg-open "$1" >/dev/null 2>&1 || true; else say "   $1"; fi; }

# After a good install: one question, never silent, never repeated, nothing sent anywhere.
star_prompt() {
  local url="https://github.com/navi-crwn/$REPO"
  [ "$STAR" = no ] && { say "   ${D}If you like $APP: $url${Z}"; return 0; }
  if [ "$STAR" = yes ] || confirm "Open the GitHub page of $APP so you can star it?" y; then
    if have gh && gh auth status >/dev/null 2>&1 && confirm "Star it right now with your GitHub login (gh)?" n; then
      gh api -X PUT "user/starred/navi-crwn/$REPO" >/dev/null 2>&1 && ok "Starred. Thank you!" || { warn "Could not star it; opening the page instead."; open_url "$url"; }
    else
      open_url "$url"
    fi
  fi
  say "   ${D}GitHub: $url${Z}"
}

# Run a step, show it, stop with a clear message when it fails.
step() { local msg="$1"; shift; printf ' %s…%s %s\n' "$D" "$Z" "$msg"; if [ "$DRY" = 1 ]; then say "   (dry run) $*"; return 0; fi; "$@" || die "Step failed: $msg"; }

common_usage() {
cat <<USAGE
Options:
  -y, --yes             No questions: use the defaults and any flags below
      --dir DIR         Install into DIR (default: this folder, or ~/$SLUG when run from a download)
      --name NAME       Name of your site, shown in the pages
      --url URL         Public address (default http://localhost:PORT)
      --port N          Port for the built-in server (default $PORT_DEFAULT)
      --run MODE        $RUN_MODES
      --hub MODE        existing | new$HUB_NOTE
      --hub-url URL     Address of the HOP ID hub (with --hub existing)
      --hub-secret S    Shared app secret (or set HOP_SSO_SECRET in the environment)
      --star / --no-star
      --dry-run         Show the steps without running them
  -h, --help
USAGE
}
# HOP family: take this app off the hub it was added to (php artisan hop:app-remove there: the registry row is
# switched off, the hub's .env says disabled, family.list and so start-all.sh drop it). Without the hub on this
# computer, say what to do there.
hop_leave_hub() {
  local hd c php="${PHP_BIN:-php}"
  hd="$(get_env .env HOP_HUB_DIR 2>/dev/null || true)"
  if [ -z "$hd" ]; then
    for c in "$(dirname "$SELF_DIR")/hel-hub" "$(dirname "$SELF_DIR")/hub"; do
      if [ -f "$c/family.list" ] && grep -qE "^$HOP_SLUG [0-9]+ $SELF_DIR\$" "$c/family.list"; then hd="$c"; break; fi
    done
  fi
  if [ -n "$hd" ] && [ -f "$hd/artisan" ]; then
    if [ "$DRY" = 1 ]; then say "   (dry run) cd $(q "$hd") && $php artisan hop:app-remove $HOP_SLUG"
    elif (cd "$hd" && "$php" artisan hop:app-remove "$HOP_SLUG" >/dev/null 2>&1); then ok "Taken off the hub in $hd: its launcher and start-all.sh no longer list $APP"
    else warn "Could not take $APP off the hub in $hd. There, run:  php artisan hop:app-remove $HOP_SLUG"; fi
  elif grep -qE "^$HUB_KEY=.+" .env 2>/dev/null; then
    say "  At the hub ($(get_env .env "$HUB_KEY")), take $APP off the list: Admin → Apps → Turn off, or there:  php artisan hop:app-remove $HOP_SLUG"
  fi
}
# Where the database of the install in folder $1 is on this computer. In docker the .env has the path inside the
# container, and the file is in the folder that compose.local.yml mounts there. Without that file /data/... is kept as
# it stands: it may be a real folder here, but when no database is in it, nobody can say that there is none.
find_db() {
  local mnt; DB_UNSURE=0
  FOUND_DB="$(get_env "$1/.env" NOTEHOP_DB)"
  if [ -z "$FOUND_DB" ]; then if [ -f "$1/compose.local.yml" ]; then FOUND_DB=/data/notehop.db; else FOUND_DB=notehop.db; fi; fi   # the server's own defaults
  case "$FOUND_DB" in /data/*)
    mnt="$(sed -n '/".*:\/data"/{s#.*"\(.*\):/data".*#\1#p;q;}' "$1/compose.local.yml" 2>/dev/null)" || mnt=""
    if [ -n "$mnt" ]; then FOUND_DB="$mnt/${FOUND_DB#/data/}"; else DB_UNSURE=1; fi ;;
  esac
  case "$FOUND_DB" in /*) ;; *) FOUND_DB="$1/${FOUND_DB#./}" ;; esac
}
main() {
# ---------------------------------------------------------------------------
# Uninstall NoteHop (Go). By default only the built program and scripts go.
# Your data goes only if you say so.
# ---------------------------------------------------------------------------
PURGE=0
while [ $# -gt 0 ]; do
  case "$1" in
    -y|--yes) YES=1 ;; --dry-run) DRY=1 ;; --purge) PURGE=1 ;;
    -h|--help) say "Usage: ./uninstall.sh [--purge] [--yes] [--dry-run]"; say "  --purge  also delete .env, the database (attachments are in it) and its copies in backups/ (asks you to type the site name)"; exit 0 ;;
    *) bad "Unknown option: $1"; exit 2 ;;
  esac; shift
done
SELF_DIR="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"
cd "$SELF_DIR"
[ -f go.mod ] || die "Run this from the NoteHop folder (go.mod not found here)."
hdr "Uninstalling NoteHop from $SELF_DIR"
# Everything that goes is named here, file by file. A folder goes only when it is empty after that: the one with the
# database can be a whole disk with other things on it.
there() { local f; for f in "$@"; do if [ -f "$f" ] || [ -L "$f" ]; then printf '%s\0' "$f"; fi; done; }
into() { local f; while IFS= read -r -d '' f; do eval "$1+=(\"\$f\")"; done; }
PROGRAM=(); DATAFILES=(); COPIES=(); SETTINGS=(); DATADIR=''
into PROGRAM < <(there bin/notehop start.sh compose.local.yml compose.local.yml.old deploy/generated/notehop.service deploy/generated/notehop.service.old)
find_db "$SELF_DIR"
if [ "$DB_UNSURE" = 0 ] || [ -f "$FOUND_DB" ]; then
  DATADIR="$(dirname "$FOUND_DB")"
  if [ -d "$DATADIR" ]; then DATADIR="$(cd "$DATADIR" && pwd)"; FOUND_DB="${DATADIR%/}/$(basename "$FOUND_DB")"; fi
  into DATAFILES < <(there "$FOUND_DB" "$FOUND_DB-wal" "$FOUND_DB-shm" "${DATADIR%/}/ssh_host_ed25519_key" "${DATADIR%/}/ssh_host_ed25519_key.pub")
fi
into COPIES < <(there backups/notehop-*.db backups/notehop-*.db-wal)
into SETTINGS < <(there .env .env.backup-*)
say "  Will remove:     the program and its start files (and stop the docker container, if there is one)"
for f in ${PROGRAM[@]+"${PROGRAM[@]}"}; do say "                   $f"; done
if [ "$PURGE" = 1 ]; then
  say "  ${R}Will also delete your data:${Z}"
  for f in ${SETTINGS[@]+"${SETTINGS[@]}"} ${DATAFILES[@]+"${DATAFILES[@]}"}; do say "                   $f"; done
  [ "${#COPIES[@]}" = 0 ] || say "                   backups/notehop-*.db (copies of the database: ${#COPIES[@]})"
  [ -f "$FOUND_DB" ] || warn "The database was not found${DATADIR:+ in $DATADIR}, so it is not deleted. Look for notehop.db yourself."
  say "  Other files in the same folders stay."
else
  say "  Will keep:       .env  ${DATADIR:-the data folder} (database and files)  backups/   (run with --purge to remove them too)"
fi
proceed "Continue?" || { say "Nothing was changed."; exit 0; }
if [ "$PURGE" = 1 ] && [ "$YES" = 0 ]; then
  NAME="$(get_env .env NOTEHOP_SITE 2>/dev/null || echo 'NoteHop')"; NAME="${NAME:-NoteHop}"
  ask CONFIRM_NAME "Type the site name ($NAME) to confirm deleting your data" ""
  [ "$CONFIRM_NAME" = "$NAME" ] || die "Not confirmed: nothing was changed."
fi
PORT="$(get_env .env NOTEHOP_ADDR)"; PORT="${PORT##*:}"
hop_leave_hub
STAYS=0
rm_() {
  local p
  for p in "$@"; do
    if [ "$DRY" = 1 ]; then say "   (dry run) rm $(q "$p")"
    elif rm -f "$p"; then ok "Removed $p"
    else warn "$p could not be removed."; STAYS=1; fi
  done
}
# rmdir_ DIR: only when nothing is left in it, and what is left is named.
rmdir_() {
  local rest
  [ "$DRY" = 0 ] && [ -d "$1" ] && [ "$1" != / ] && [ "$1" != "$HOME" ] || return 0
  rest="$(ls -A "$1")"
  if [ -n "$rest" ]; then warn "$1 stays, with what is not NoteHop's: $(printf '%s\n' "$rest" | sed -n 1,5p | paste -sd, - | sed 's/,/, /g')$([ "$(printf '%s\n' "$rest" | wc -l)" -le 5 ] || echo ' …')"; STAYS=1
  elif rmdir "$1" 2>/dev/null; then ok "Removed $1"
  else warn "$1 is empty now, but it could not be removed."; fi
}
if [ -f compose.local.yml ] && have docker; then
  if [ "$DRY" = 1 ]; then say "   (dry run) docker compose down"; else docker compose -f compose.local.yml down >/dev/null 2>&1 && ok "Stopped the docker container"; fi
fi
if have systemctl && systemctl list-unit-files 2>/dev/null | grep '^notehop.service' >/dev/null; then
  warn "A systemd service named notehop is installed. Remove it yourself:  sudo systemctl disable --now notehop && sudo rm /etc/systemd/system/notehop.service && sudo systemctl daemon-reload"
fi
rm_ ${PROGRAM[@]+"${PROGRAM[@]}"}
rmdir_ bin; rmdir_ deploy/generated
if [ "$PURGE" = 1 ]; then
  rm_ ${DATAFILES[@]+"${DATAFILES[@]}"} ${COPIES[@]+"${COPIES[@]}"} ${SETTINGS[@]+"${SETTINGS[@]}"}
  rmdir_ backups
  # Without the database this may be the empty place of a disk that is not connected: then the folder stays.
  if [ "${#DATAFILES[@]}" -gt 0 ] && [ "$DATADIR" != "$SELF_DIR" ]; then rmdir_ "$DATADIR"; fi
fi
hdr "Done"
if [ "$DRY" = 1 ]; then ok "Dry run finished: nothing was removed"; return 0; fi
ok "NoteHop was removed from this folder."
case "$PORT" in ''|*[!0-9]*) ;; *) port_free "$PORT" || warn "Something still runs on port $PORT. If that is NoteHop, stop it (Ctrl+C where it was started)." ;; esac
if [ "$PURGE" = 0 ]; then say "  The folder itself ($SELF_DIR) is still here, with .env and backups/$(case "$DATADIR/" in "$SELF_DIR/"*) printf ' and the database' ;; esac) in it."
elif [ "$STAYS" = 1 ]; then say "  The folder itself ($SELF_DIR) is still here. Look at what stays (above) before you delete it."
else say "  The folder itself is still here: delete it yourself when you are sure:  rm -rf $(q "$SELF_DIR")"; fi

}
main "$@"; exit $?
