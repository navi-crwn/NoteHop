#!/usr/bin/env bash
# NoteHop: one-command installer. Run it from a clone, or straight from GitHub:
#   curl -fsSL https://raw.githubusercontent.com/navi-crwn/NoteHop/main/install.sh | bash
# Add --yes to take every default. --help lists the options.
APP='NoteHop'; HOP_SLUG='notehop'; SHARES_DB=0; HUB_KEY='NOTEHOP_SSO_URL'; SLUG='notehop'; REPO='NoteHop'; PORT_DEFAULT=8085
# What changes when an app that ran on its own joins a hub (shown before it does).
JOIN_NOTE='People then sign in with HOP ID. Accounts made with a NoteHop password stay as they are, with their notes,
but they are not linked to a HOP ID: someone who signs in with HOP ID gets a new, empty NoteHop account.'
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
# PHP_BIN: the PHP that runs the hub's artisan, chosen as the hub installer does: PHP_BIN from the
# environment, else php8.3 when it is installed, else php.
if [ -z "${PHP_BIN:-}" ]; then if have php8.3; then PHP_BIN=php8.3; else PHP_BIN=php; fi; fi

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
      --hub MODE        new (install the HOP hub with this app; default) | existing (join a hub you run)
      --hub-dir DIR     The hub's folder on this computer (existing: join it; new: install it there)
      --hub-url URL     The hub's address, when it is on another computer (with --hub existing)
      --hub-secret S    This app's secret at that hub (or set HOP_SSO_SECRET in the environment)
      --hub-port N      Port of a new hub (default: the first free one from 8000)
      --apps LIST       Afterwards also install these HOP apps (comma list, e.g. pixelhop,notehop; "all")
      --star / --no-star
      --dry-run         Show the steps without running them
  -h, --help
USAGE
}
# ---------------------------------------------------------------------------
# HOP family (the same in every app installer): every app installs together with the HOP hub (HEL.ink,
# HOP ID) and signs people in through it. Two choices: join a hub that runs already, or install the hub
# with this app (and, if you like, pick more apps). There is no "standalone" any more.
# Each installer sets HOP_SLUG (its name at the hub), SHARES_DB (1: keeps its data in the hub's database)
# and, for an app that used to run on its own, HUB_KEY (its .env key for the hub address) and JOIN_NOTE.
# ---------------------------------------------------------------------------
HOP_GIT="${HOP_GIT_BASE:-https://github.com/navi-crwn}"
hub_standalone_gone() {
  bad "--hub standalone is not supported any more."
  {
    say "  Every HOP app now installs together with the HOP hub (HEL.ink): one HOP ID account for every app,"
    say "  and one place to switch apps on and off. Choose one of these instead:"
    say "    --hub new        install the hub next to $APP (all on this computer; a minute more)"
    say "    --hub existing   join a hub you already run: --hub-dir DIR (same computer) or --hub-url URL --hub-secret S"
    say "  An $APP that already runs on its own keeps running: its ./update.sh updates it and offers to join a hub."
  } >&2
  exit 2
}
hub_secret_prompt() {
  if [ "$SHARES_DB" = 1 ] || [ "$HOP_SLUG" = pixelhop ]; then echo "The hub's shared secret (HOP_SSO_SECRET in the hub's .env, hidden)?"
  else echo "The secret of $APP at the hub (hidden; the hub's Admin → Apps page gives it when you add $APP)?"; fi
}
hub_questions() {
  [ "$HUB" = standalone ] && hub_standalone_gone
  # A hub folder given on the command line without --hub: join it when it is installed, else install it there.
  if [ -z "$HUB" ] && [ -n "$HUB_DIR" ]; then if [ -f "$HUB_DIR/.env" ]; then HUB=existing; else HUB=new; fi; fi
  say ""
  say "  ${B}Accounts (HOP ID).${Z} $APP signs people in with the HOP hub (HEL.ink): one account for every HOP app."
  say "    existing  = join a HOP hub I already run"
  say "    new       = install the HOP hub together with $APP now (you can pick more HOP apps after)"
  choose HUB "Which one?" new existing new
  case "$HUB" in
    existing)
      ask HUB_DIR "The hub's folder, if the hub is on this computer (press Enter if it is on another one)?" ""
      case "$HUB_DIR" in "~"*) HUB_DIR="$HOME${HUB_DIR#\~}" ;; esac
      if [ -n "$HUB_DIR" ]; then
        [ -f "$HUB_DIR/artisan" ] && [ -f "$HUB_DIR/.env" ] || die "No installed hub in $HUB_DIR (artisan and .env not both there)."
        HUB_DIR="$(cd "$HUB_DIR" && pwd)"
        HUB_URL="$(get_env "$HUB_DIR/.env" APP_URL)"; HUB_URL="${HUB_URL%/}"
        say "  ${D}Hub: $HUB_URL ($HUB_DIR). $APP adds itself there.${Z}"
      else
        [ "$SHARES_DB" = 1 ] && say "  ${D}$APP keeps its data in the hub's database: from another computer that is the hub's MySQL/MariaDB database (asked next).${Z}"
        ask HUB_URL "Address of the hub (e.g. https://hub.example.com)?" ""
        [ -n "$HUB_URL" ] || die "The hub's address is needed (--hub-url), or its folder on this computer (--hub-dir)."
        HUB_URL="${HUB_URL%/}"
        [ -n "$HUB_SECRET" ] || ask_secret HUB_SECRET "$(hub_secret_prompt)"
        if [ "${#HUB_SECRET}" -lt 32 ]; then
          bad "The secret must be at least 32 characters."
          say "  ${D}Get it at the hub: Admin → Apps → Add $APP (it shows the secret once), or on the hub's computer:${Z}" >&2
          say "    php artisan hop:app-add $HOP_SLUG --url $URL" >&2
          exit 1
        fi
      fi ;;
    new)
      ask HUB_DIR "Install the hub into which folder?" "$(dirname "$DIR")/hel-hub"
      case "$HUB_DIR" in "~"*) HUB_DIR="$HOME${HUB_DIR#\~}" ;; esac ;;
  esac
}
# Before an app that ran on its own joins a hub: say what changes, keep a copy of its database.
hub_join_check() {
  [ -n "${HUB_KEY:-}" ] && [ -f "$DIR/.env" ] || return 0
  grep -qE "^${HUB_KEY}=.+" "$DIR/.env" 2>/dev/null && return 0
  say ""
  warn "This $APP runs on its own today. Joining a hub changes how people sign in:"
  printf '%s\n' "$JOIN_NOTE" | sed 's/^/     /' >&2
  confirm "Join the hub now?" y || { say "Nothing was changed."; exit 0; }
  JOINING=1
}
hub_join_backup() {
  [ "${JOINING:-0}" = 1 ] && [ -n "${JOIN_DB:-}" ] || return 0
  if [ "$DRY" = 1 ]; then say "   (dry run) copy $JOIN_DB to backups/"; return 0; fi
  if [ ! -f "$JOIN_DB" ]; then
    if no_db_yet "$JOIN_DB"; then say "   No database at $JOIN_DB yet, so there is nothing to copy."; return 0; fi
    die "The database $JOIN_DB cannot be found or reached from this account, so it cannot be copied first and $APP did not join the hub."
  fi
  mkdir -p backups && chmod 700 backups || die "The folder backups/ cannot be made or changed, so the database cannot be copied first."
  local out; out="backups/$HOP_SLUG-before-hub-$(date +%Y%m%d-%H%M%S).db"
  # without a copy there is no way back, so a failed one stops here
  copy_db "$JOIN_DB" "$out" || die "The database could not be copied, or it is damaged (see above), so this app did not join the hub. Free some space or check the permissions of $JOIN_DB, then run this again."
  ok "Database copied to $out before joining the hub"
}
# HUB=new: install the hub (or use the one that is there), without its own app checklist.
hub_install_new() {
  hdr "Installing the hub first (HEL.ink)"
  if [ -f "$HUB_DIR/.env" ] && [ -f "$HUB_DIR/artisan" ]; then
    HUB_URL="$(get_env "$HUB_DIR/.env" APP_URL)"; HUB_URL="${HUB_URL%/}"
    ok "A hub is already installed in $HUB_DIR ($HUB_URL): using it"
  else
    if [ -z "$HUB_PORT" ]; then HUB_PORT="$(free_port 8000)"; [ "$HUB_PORT" = "$PORT" ] && HUB_PORT="$(free_port $((PORT + 1)))"; fi
    HUB_URL="http://localhost:$HUB_PORT"
    [ -f "$HUB_DIR/artisan" ] || step "Downloading HEL.ink into $HUB_DIR" git clone --depth 1 "$HOP_GIT/HEL.ink.git" "$HUB_DIR"
    NO_FAMILY=1 step "Installing the hub (needs PHP, Composer and Node)" bash "$HUB_DIR/install.sh" --yes --no-star --dir "$HUB_DIR" --name "HOP" --url "$HUB_URL" --port "$HUB_PORT" --db sqlite ${ADMIN:+--admin "$ADMIN"}
  fi
  [ "$DRY" = 1 ] || HUB_DIR="$(cd "$HUB_DIR" && pwd)"
}
# With the hub on this computer: add this app there (php artisan hop:app-add: registry row, secret, the hub's
# .env, family.list) and take the secret it answers with. Replaces the tinker lines of older installers.
hub_register() {
  [ -n "$HUB_DIR" ] || return 0
  local here; here="$(pwd)"
  if [ "$DRY" = 1 ]; then say "   (dry run) cd $(q "$HUB_DIR") && $PHP_BIN artisan hop:app-add $HOP_SLUG --url $URL --dir $(q "$here") --port $PORT --print-secret"; return 0; fi
  have "$PHP_BIN" || die "PHP ($PHP_BIN) is needed to add $APP to the hub in $HUB_DIR."
  (cd "$HUB_DIR" && "$PHP_BIN" artisan list --raw 2>/dev/null | grep '^hop:app-add ' >/dev/null) \
    || die "The hub in $HUB_DIR is too old to add apps by itself. Update it first:  cd $(q "$HUB_DIR") && ./update.sh   (then run this again)"
  local s
  s="$(cd "$HUB_DIR" && "$PHP_BIN" artisan hop:app-add "$HOP_SLUG" --url "$URL" --dir "$here" --port "$PORT" --print-secret)" \
    || die "Could not add $APP to the hub in $HUB_DIR (see above)."
  s="$(printf '%s\n' "$s" | tail -n 1)"
  [ "${#s}" -ge 32 ] || die "The hub gave no usable secret for $APP."
  HUB_SECRET="$s"
  ok "Added $APP to the hub ($HUB_URL)"
}
# LinkHop and BioHop: the database settings of the hub, whose database they share.
hub_db_from_hub() {
  [ -n "$HUB_DIR" ] && [ -f "$HUB_DIR/.env" ] || return 0
  DB="$(get_env "$HUB_DIR/.env" DB_CONNECTION)"
  case "$DB" in
    sqlite) DB_PATH="$(get_env "$HUB_DIR/.env" DB_DATABASE)"; [ -n "$DB_PATH" ] || DB_PATH="$HUB_DIR/database/database.sqlite"
            case "$DB_PATH" in /*) ;; *) DB_PATH="$HUB_DIR/$DB_PATH" ;; esac ;;
    mysql|mariadb) DB=mysql; DB_HOST="$(get_env "$HUB_DIR/.env" DB_HOST)"; DB_PORT="$(get_env "$HUB_DIR/.env" DB_PORT)"; DB_NAME="$(get_env "$HUB_DIR/.env" DB_DATABASE)"
                   DB_USER="$(get_env "$HUB_DIR/.env" DB_USERNAME)"; DB_PASS="$(get_env "$HUB_DIR/.env" DB_PASSWORD)" ;;
    *) die "The hub in $HUB_DIR uses a database $APP does not know ('$DB')." ;;
  esac
}
# LinkHop and BioHop: after the migrations, the hub's tables must be there, or every page would be an error.
hub_db_check() {
  [ "$SHARES_DB" = 1 ] && [ "$DRY" = 0 ] || return 0
  local c f
  c="$(get_env .env DB_CONNECTION)"; f="$(get_env .env DB_DATABASE)"
  if [ "$c" = sqlite ]; then
    "$PHP_BIN" -r '$p = new PDO("sqlite:".$argv[1]); foreach (["users", "sessions", "apps"] as $t) { $p->query("select 1 from $t limit 1"); }' "$f" >/dev/null 2>&1 && return 0
  else
    P="$(get_env .env DB_PASSWORD)" "$PHP_BIN" -r '$p = new PDO("mysql:host=".$argv[1].";port=".$argv[2].";dbname=".$argv[3], $argv[4], getenv("P")); foreach (["users", "sessions", "apps"] as $t) { $p->query("select 1 from $t limit 1"); }' \
      "$(get_env .env DB_HOST)" "$(get_env .env DB_PORT)" "$f" "$(get_env .env DB_USERNAME)" >/dev/null 2>&1 && return 0
  fi
  bad "$APP is not installed: its database ($f) is not the hub's (no users, sessions or apps table in it)."
  say "  $APP keeps its data in the hub's database. Run this again with the hub's folder (same computer):" >&2
  say "    ./install.sh --hub existing --hub-dir /path/to/the/hub" >&2
  say "  or, from another computer, the hub's MySQL/MariaDB details (--db mysql --db-host … --db-name …)." >&2
  exit 1
}
# LinkHop and BioHop with the hub on this computer: the database keys of .env are the hub's, also in a kept .env.
hub_db_to_env() {
  [ "$SHARES_DB" = 1 ] && [ -n "$HUB_DIR" ] && [ "$DRY" = 0 ] || return 0
  set_env .env DB_CONNECTION "$DB"
  if [ "$DB" = sqlite ]; then set_env .env DB_DATABASE "$DB_PATH"
  else set_env .env DB_HOST "$DB_HOST"; set_env .env DB_PORT "$DB_PORT"; set_env .env DB_DATABASE "$DB_NAME"; set_env .env DB_USERNAME "$DB_USER"; set_env .env DB_PASSWORD "$DB_PASS"; fi
}
hub_closing() {
  if [ -n "$HUB_DIR" ]; then
    say "  ${B}Start the hub and every app:${Z}  $(q "$HUB_DIR")/start-all.sh     (sign in at $HUB_URL${ADMIN:+ with $ADMIN}, then open $APP)"
  else
    say "  ${B}At the hub ($HUB_URL):${Z} $APP must be added there once, if that is not done yet: the hub's Admin → Apps page, or on the hub's computer:"
    say "    php artisan hop:app-add $HOP_SLUG --url $URL"
  fi
  say "  ${B}Admin tools:${Z} $APP is managed (users, reports, settings) in Imperium, the HOP admin panel."
  if [ -n "$HUB_DIR" ]; then say "    Install it with:  $(q "$HUB_DIR")/install-family.sh --add imperium"; else say "    See https://github.com/navi-crwn/Imperium"; fi
}
# HUB=new (or --apps): offer the family checklist to install more HOP apps next to this one.
hub_offer_family() {
  [ -z "${NO_FAMILY:-}" ] && [ -n "$HUB_DIR" ] && [ -f "$HUB_DIR/install-family.sh" ] || return 0
  local f; f=(--hub-dir "$HUB_DIR" --dir "$(dirname "$(pwd)")" --no-star)
  [ "$YES" = 1 ] && f+=(--yes); [ "$DRY" = 1 ] && f+=(--dry-run)
  if [ "$APPS_SET" = 1 ]; then
    hdr "More HOP apps"
    bash "$HUB_DIR/install-family.sh" "${f[@]}" --apps "$APPS" || warn "Not every app was installed (see above): $(q "$HUB_DIR")/install-family.sh --add APP"
  elif [ "$HUB" = new ] && [ "$YES" = 0 ] && [ "$INTERACTIVE" = 1 ]; then
    if confirm "Install other HOP apps next to $APP now? (you get a checklist)" n; then
      bash "$HUB_DIR/install-family.sh" "${f[@]}" || warn "Not every app was installed (see above): $(q "$HUB_DIR")/install-family.sh --add APP"
    else
      say "  ${D}Later: $(q "$HUB_DIR")/install-family.sh --add APP${Z}"
    fi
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
# Only a folder that can be looked into, and that is surely the right one, can show that there is no database yet.
no_db_yet() { [ "$DB_UNSURE" = 0 ] && [ -d "$(dirname "$1")" ] && [ -x "$(dirname "$1")" ]; }
# copy_db DB OUT: a whole copy of the database, also while NoteHop runs, that passed a check. False when that cannot be done.
# Without the sqlite3 tool the program makes the copy itself, in Docker inside the container.
copy_db() {
  local db="$1" out="$2" in
  if have sqlite3; then
    (umask 077; sqlite3 "$db" ".backup '$out'") && [ "$(sqlite3 "$out" 'PRAGMA integrity_check;' 2>/dev/null)" = ok ] && return 0
  elif [ -x bin/notehop ]; then
    bin/notehop backup -db "$db" "$out" && return 0
  elif [ -f compose.local.yml ] && have docker; then
    in=".copy-$$.db"
    if docker compose -f compose.local.yml run --rm -T --no-deps notehop backup -db "/data/$(basename "$db")" "/data/$in" \
      && (umask 077; cp "$(dirname "$db")/$in" "$out"); then rm -f "$(dirname "$db")/$in"; return 0; fi
    rm -f "$(dirname "$db")/$in"
  else
    # No program here, so nothing writes to the database. What was written last is still in the -wal file.
    warn "Neither the sqlite3 tool nor bin/notehop is here, so this is a plain file copy that nothing has checked."
    (umask 077; cp "$db" "$out" && { [ ! -f "$db-wal" ] || cp "$db-wal" "$out-wal"; }) && return 0
  fi
  rm -f "$out" "$out-wal"; return 1
}

main() {
# ---------------------------------------------------------------------------
# Install NoteHop (a single Go program + one SQLite file). Safe to run again: it
# never overwrites an existing .env without asking, and never deletes anything.
# ---------------------------------------------------------------------------
claim_tty "$@"
SELF="${BASH_SOURCE[0]:-$0}"
SELF_DIR="$(cd "$(dirname "$SELF")" 2>/dev/null && pwd || pwd)"
DIR=''; NAME=''; URL=''; PORT=''; RUN=''; HUB=''; HUB_URL=''; HUB_SECRET="${HOP_SSO_SECRET:-}"; HUB_DIR=''; HUB_PORT=''; APPS=''; APPS_SET=0; JOINING=0; ADMIN=''; DATA=''
RUN_MODES='foreground (start.sh, default) | systemd (prints the unit and the commands) | docker (compose file) | none'
HUB_NOTE=''

usage() { say "Usage: ./install.sh [options]"; say ""; common_usage; say "      --data DIR          Where the database and files live (default <folder>/data)"; }
while [ $# -gt 0 ]; do
  case "$1" in
    --dir|--name|--url|--port|--run|--hub|--hub-*|--data|--apps)
      case "${2:-}" in ''|--*) bad "$1 needs a value"; usage; exit 2 ;; esac ;;
  esac
  case "$1" in
    -y|--yes) YES=1 ;; --dry-run) DRY=1 ;; --star) STAR=yes ;; --no-star) STAR=no ;;
    --dir) DIR="$2"; shift ;; --name) NAME="$2"; shift ;; --url) URL="$2"; shift ;; --port) PORT="$2"; shift ;;
    --run) RUN="$2"; shift ;; --hub) HUB="$2"; shift ;; --hub-url) HUB_URL="$2"; shift ;; --hub-secret) HUB_SECRET="$2"; shift ;;
    --data) DATA="$2"; shift ;; --hub-dir) HUB_DIR="$2"; shift ;; --hub-port) HUB_PORT="$2"; shift ;; --apps) APPS="$2"; APPS_SET=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) bad "Unknown option: $1"; usage; exit 2 ;;
  esac; shift
done

say "${B}NoteHop${Z} installer"
say "${D}Free and open source. Nothing is sent anywhere; this script only runs on your machine.${Z}"
[ "$(id -u)" = 0 ] && warn "You are running as root. Not needed: the program and its files work as a normal user."

# --- 1. Checks ---------------------------------------------------------------
hdr "Checking this computer"
PROBLEMS=0
need() { bad "$1"; say "     ${D}$2${Z}"; PROBLEMS=$((PROBLEMS + 1)); }
GOWANT="$(sed -n 's/^go \([0-9.]*\).*/\1/p' "$SELF_DIR/go.mod" 2>/dev/null | sed -n 1p || true)"; GOWANT="${GOWANT:-1.27}"
HAVE_GO=0; HAVE_DOCKER=0
if have go; then
  GOV="$(go env GOVERSION 2>/dev/null | sed 's/^go//')"
  if version_ge "${GOV:-0}" "$GOWANT"; then ok "Go $GOV"; HAVE_GO=1; else warn "Go $GOV is older than $GOWANT; Go can fetch the right version itself (GOTOOLCHAIN=auto, default) when it has internet."; HAVE_GO=1; fi
fi
if have docker && docker info >/dev/null 2>&1; then ok "Docker"; HAVE_DOCKER=1; fi
[ "$HAVE_GO" = 0 ] && [ "$HAVE_DOCKER" = 0 ] && need "Neither Go nor Docker is installed" "Install Go (https://go.dev/dl, macOS: brew install go) or Docker (https://docs.docker.com/get-docker)"
have git && ok "git" || warn "git is not installed (only needed to download or update NoteHop)"
have curl && ok "curl" || warn "curl is not installed (only used for the self-test at the end)"
FREE="$(disk_free_mb "$SELF_DIR")"; [ "${FREE:-0}" -ge 700 ] 2>/dev/null && ok "Disk: ${FREE} MB free" || warn "Less than 700 MB free (${FREE:-?} MB)"
[ "$PROBLEMS" -gt 0 ] && die "$PROBLEMS thing(s) to fix first (see above). Run this again when done; it is safe to repeat."

# --- 2. Questions ------------------------------------------------------------
hdr "A few questions (press Enter for the suggestion)"
if [ -f "$SELF_DIR/go.mod" ] && [ -z "$DIR" ]; then DIR="$SELF_DIR"; fi
ask DIR "Install into which folder?" "$HOME/notehop"
case "$DIR" in "~"*) DIR="$HOME${DIR#\~}" ;; esac
if [ -d "$DIR" ]; then DIR="$(cd "$DIR" && pwd)"; else case "$DIR" in /*) ;; *) DIR="$(pwd)/${DIR#./}" ;; esac; fi
# Run again over an install: what is there stays (hub, name, address, port, data, the way it runs) unless a flag says
# otherwise. A new hub or an empty database next to the old one would leave everybody without their account and notes.
OLD_URL=''; OLD_PORT=''; OLD_RUN=''; OLD_ADDR=''; OLD_BIND='127.0.0.1:'
if [ -f "$DIR/.env" ]; then
  old() { get_env "$DIR/.env" "$1"; }
  OLD_URL="$(old NOTEHOP_BASE_URL)"; OLD_URL="${OLD_URL%/}"; NAME="${NAME:-$(old NOTEHOP_SITE)}"
  if [ -f "$DIR/compose.local.yml" ]; then
    OLD_RUN=docker; OLD_BIND="$(sed -n 's/^ *- *"*\([0-9.:]*\):8080"*.*/\1/p' "$DIR/compose.local.yml" | sed -n 1p)"
    OLD_PORT="${OLD_BIND##*:}"; OLD_BIND="${OLD_BIND%"$OLD_PORT"}"
  else
    OLD_RUN=foreground; [ -f "$DIR/deploy/generated/notehop.service" ] && OLD_RUN=systemd
    OLD_ADDR="$(old NOTEHOP_ADDR)"; OLD_ADDR="${OLD_ADDR:-:8080}"; OLD_PORT="${OLD_ADDR##*:}"
  fi
  PORT="${PORT:-$OLD_PORT}"; RUN="${RUN:-$OLD_RUN}"
  OLD_HUB="$(old NOTEHOP_SSO_URL)"; OLD_SECRET="$(old NOTEHOP_SSO_SECRET)"
  if [ -n "$OLD_HUB" ] && [ "${#OLD_SECRET}" -ge 32 ] && [ -z "$HUB_DIR$HUB_URL" ] && { [ -z "$HUB" ] || [ "$HUB" = existing ]; }; then
    HUB=existing; HUB_DIR="$(old HOP_HUB_DIR)"
    if [ -z "$HUB_DIR" ] || [ ! -f "$HUB_DIR/artisan" ] || [ ! -f "$HUB_DIR/.env" ]; then HUB_DIR=''; HUB_URL="$OLD_HUB"; HUB_SECRET="${HUB_SECRET:-$OLD_SECRET}"; fi
    say "  ${D}Keeping the hub from the existing .env: $OLD_HUB (--hub changes it)${Z}"
  fi
elif [ -e /etc/notehop/notehop.env ]; then
  warn "NoteHop is on this computer already: the service from deploy/install.sh (/etc/notehop, database in /var/lib/notehop)."
  warn "This would be a second one with an empty database. To update the one that is there:  sudo ./deploy/install.sh"
  confirm "Install a second one?" n || { say "Nothing was changed."; exit 1; }
fi
find_db "$DIR"; OLD_DB="$FOUND_DB"
if [ "$DB_UNSURE" = 1 ] && [ ! -f "$OLD_DB" ] && [ -z "$DATA" ]; then
  die "The database is $OLD_DB inside a container, and compose.local.yml does not say which folder that is on this computer. Run this again with --data and that folder."
fi
ask NAME "What do you want to call your site?" "NoteHop"
PORT_SUGGEST="$(free_port 8085)"   # 8090 is Imperium's default
ask PORT "Port?" "$PORT_SUGGEST"
case "$PORT" in ''|*[!0-9]*) die "Port must be a number" ;; esac
[ "$PORT" = "$OLD_PORT" ] || port_free "$PORT" || warn "Port $PORT is in use right now; pick another with --port if the self-test fails."
if [ -z "$URL" ] && [ -n "$OLD_URL" ]; then
  URL="$OLD_URL"
  case "$URL" in "http://localhost:$OLD_PORT"|"http://127.0.0.1:$OLD_PORT") URL="${URL%:*}:$PORT" ;; esac   # it names the port
  say "  ${D}Keeping the address from the existing .env: $URL${Z}"
fi
ask URL "Public address of NoteHop (https://... if it will be on the internet)?" "http://localhost:$PORT"
URL="${URL%/}"
DB_FILE=notehop.db; DATA_DEFAULT="$DIR/data"
if [ -f "$OLD_DB" ] || { [ -f "$DIR/.env" ] && [ "$DB_UNSURE" = 0 ]; }; then DB_FILE="$(basename "$OLD_DB")"; DATA_DEFAULT="$(dirname "$OLD_DB")"; fi
ask DATA "Where should the database and files live?" "$DATA_DEFAULT"
case "$DATA" in "~"*) DATA="$HOME${DATA#\~}" ;; /*) ;; *) DATA="$DIR/${DATA#./}" ;; esac
DATA="${DATA%/}"
if [ -f "$OLD_DB" ] && [ ! -f "$DATA/$DB_FILE" ]; then
  warn "The notes and accounts are in $OLD_DB, and there is no database in $DATA: NoteHop would start empty."
  say "     To move them: stop NoteHop, move $DB_FILE (and $DB_FILE-wal, if it is there) to $DATA, then run this again." >&2
  confirm "Start with an empty database?" n || { say "Nothing was changed."; exit 1; }
fi
if [ -f "$DIR/.env" ] && [ -n "$(get_env "$DIR/.env" NOTEHOP_DB)" ] && [ ! -f "$OLD_DB" ] && [ ! -f "$DATA/$DB_FILE" ]; then
  warn "The .env says the database is $OLD_DB, but it is not there: NoteHop would start empty."
  say "     If it is on a disk that is not connected, connect that disk and run this again." >&2
  say "     If NoteHop never ran here, delete $DIR/.env and run this again." >&2
  confirm "Start with an empty database?" n || { say "Nothing was changed."; exit 1; }
fi
hub_questions
hub_join_check   # an install that ran on its own: say what changes when it joins
JOIN_DB=""; if [ "$JOINING" = 1 ]; then JOIN_DB="$OLD_DB"; fi
RUN_DEFAULT=foreground
choose RUN "How will it run?" "$RUN_DEFAULT" foreground systemd docker none
if [ "$RUN" = docker ] && [ "$HAVE_DOCKER" = 0 ]; then die "Docker is not available here. Choose foreground or systemd, or install Docker."; fi
if [ "$RUN" != docker ] && [ "$HAVE_GO" = 0 ]; then die "Go is not installed: choose docker as the way to run it, or install Go."; fi

# --- 3. Summary --------------------------------------------------------------
hdr "Summary"
say "  Site name   $NAME"
say "  Folder      $DIR"
say "  Address     $URL   (port $PORT)"
say "  Data        $DATA"
say "  Accounts    $([ "$HUB" = new ] && echo "HOP ID from a new hub in $HUB_DIR" || echo "HOP ID from the hub ${HUB_URL:-in $HUB_DIR}")"
say "  Run         $RUN"
confirm "Install now?" y || { say "Nothing was changed."; exit 0; }
[ "$DRY" = 1 ] && say "${Y}Dry run: nothing below is executed.${Z}"

# --- 4. Get the code (when run from a download) ---------------------------------
if [ ! -f "$DIR/go.mod" ]; then
  have git || die "git is needed to download NoteHop"
  step "Downloading NoteHop into $DIR" git clone --depth 1 "$HOP_GIT"/NoteHop.git "$DIR"
fi
if ! cd "$DIR" 2>/dev/null; then
  # A dry run of a fresh install has nothing downloaded: show the remaining steps anyway.
  if [ "$DRY" = 1 ]; then say "   (dry run) the steps below run in $DIR once it is downloaded"; else die "Cannot enter $DIR"; fi
fi

# --- 5. The hub ---------------------------------------------------------------------
hub_join_backup   # first, so that a failed copy leaves the hub and this app as they were
if [ "$HUB" = new ]; then
  hub_install_new
  hdr "Back to $APP"
fi
if [ "$JOINING" = 0 ] && [ -f "$OLD_DB" ] && [ "$DRY" = 0 ]; then   # the new program may change the database when it starts
  mkdir -p backups && chmod 700 backups || die "The folder backups/ cannot be made or changed, so the database cannot be copied first."
  OUT="backups/notehop-$(date +%Y%m%d-%H%M%S).db"
  copy_db "$OLD_DB" "$OUT" || die "The database could not be copied, or it is damaged (see above), so nothing was changed. Free some space or check the permissions of $OLD_DB, then run this again."
  ok "Database copied to $OUT"
fi
hub_register   # with the hub on this computer: add this app there (php artisan hop:app-add) and take its secret

# --- 6. Install --------------------------------------------------------------------
hdr "Installing"
[ "$DRY" = 1 ] || mkdir -p "$DATA"
VERSION="$(git describe --tags --always --dirty 2>/dev/null || echo dev)"
if [ "$RUN" != docker ]; then
  [ "$DRY" = 1 ] || mkdir -p bin
  step "Building NoteHop $VERSION" env CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o bin/notehop ./cmd/notehop
fi

if [ -f .env ] && [ "$DRY" = 0 ]; then
  if confirm ".env already exists. Keep it?" y; then KEEP_ENV=1; else cp .env ".env.backup-$(date +%Y%m%d%H%M%S)"; KEEP_ENV=0; ok "Old .env saved next to it"; fi
else KEEP_ENV=0; fi
# put KEY VALUE: a line that is right already stays as it is written, unless start.sh cannot read it (older installers
# wrote a name like Bob's without quotes).
put() {
  case "$(sed -n "s/^$1=//p" .env | sed -n 1p)" in
    [\"\']*|'') ;;
    *[!A-Za-z0-9_./:@%+,=-]*) set_env .env "$1" "$2"; return ;;
  esac
  [ "$(get_env .env "$1")" = "$2" ] || set_env .env "$1" "$2"
}
if [ "$DRY" = 0 ]; then   # the answers above, in a new .env and in one that is kept
  if [ "$KEEP_ENV" = 0 ]; then (umask 077; : >.env); chmod 600 .env; OLD_URL=''; set_env .env NOTEHOP_REGISTRATION 1; fi
  if [ "$RUN" = docker ]; then ADDRV=":8080"; DATAV="/data"
  else
    DATAV="$DATA"; ADDRV="${OLD_ADDR:-127.0.0.1:}"; ADDRV="${ADDRV%:*}:$PORT"
  fi
  put NOTEHOP_ADDR "$ADDRV"
  # a path that names the same file already stays as it is
  if [ "$KEEP_ENV" = 0 ] || [ "$OLD_DB" != "$DATA/$DB_FILE" ] || [ "$RUN" != "$OLD_RUN" ]; then put NOTEHOP_DB "$DATAV/$DB_FILE"; fi
  put NOTEHOP_SITE "$NAME"
  if [ "$URL" != "$OLD_URL" ]; then
    put NOTEHOP_BASE_URL "$URL"
    case "$URL" in https://*) put NOTEHOP_TRUST_PROXY 1 ;; *) put NOTEHOP_TRUST_PROXY 0 ;; esac
  fi
  put NOTEHOP_SSO_URL "$HUB_URL"; put NOTEHOP_SSO_SECRET "$HUB_SECRET"
  [ -n "$(get_env .env NOTEHOP_SSO_NAME)" ] || set_env .env NOTEHOP_SSO_NAME "HOP ID"
  [ -n "$(get_env .env NOTEHOP_SSO_CLIENT)" ] || set_env .env NOTEHOP_SSO_CLIENT notehop
  put HOP_HUB_DIR "$HUB_DIR"   # for update.sh and uninstall.sh; empty for a hub on another computer
  chmod 600 .env
  ok "Wrote .env (private to you; never committed), connected to the hub $HUB_URL"
fi

# --- 7. Run scripts ---------------------------------------------------------------------
if [ "$DRY" = 0 ]; then
  cat >start.sh <<START
#!/usr/bin/env bash
# Start NoteHop. Stop with Ctrl+C.
cd "\$(dirname "\$0")"
set -a; . ./.env; set +a
exec ./bin/notehop
START
  chmod +x start.sh
  # Another way to run than before: the file of the old way goes aside, or update.sh would go on with it.
  if [ "$RUN" != docker ] && [ -f compose.local.yml ]; then
    mv compose.local.yml compose.local.yml.old
    warn "NoteHop ran in Docker until now. Stop that one:  cd $(q "$DIR") && docker compose -f compose.local.yml.old down"
  fi
  if [ "$RUN" != systemd ] && [ -f deploy/generated/notehop.service ]; then
    mv deploy/generated/notehop.service deploy/generated/notehop.service.old
    warn "NoteHop was set up as a service until now. If it is installed, stop that one:  sudo systemctl disable --now notehop"
  fi
  if [ "$RUN" = docker ]; then
    [ "$OLD_RUN" = docker ] && cp compose.local.yml compose.local.yml.old   # in case somebody changed it
    # The image runs as a user of its own, who may not write into the data folder made here, and then the server stops
    # at once. So it runs as the owner of the database, or of the folder when there is none yet.
    OWN="$DATA"; [ -f "$DATA/$DB_FILE" ] && OWN="$DATA/$DB_FILE"
    RUN_AS="$(stat -c '%u:%g' "$OWN" 2>/dev/null || stat -f '%u:%g' "$OWN")"
    cat >compose.local.yml <<COMPOSE
# Written by install.sh. Start: docker compose -f compose.local.yml up -d --build
services:
  notehop:
    build:
      context: .
      args:
        VERSION: "$VERSION"
    restart: unless-stopped
    user: "$RUN_AS"
    ports:
      - "$OLD_BIND$PORT:8080"
    env_file: .env
    volumes:
      - "$DATA:/data"
COMPOSE
    ok "Wrote compose.local.yml"
  fi
  if [ "$RUN" = systemd ]; then
    mkdir -p deploy/generated
    UDIR="${DIR//%/%%}"   # systemd replaces %h and the like, and in a command $NAME too
    cat >deploy/generated/notehop.service <<UNIT
[Unit]
Description=NoteHop
After=network-online.target
Wants=network-online.target

[Service]
User=$(id -un)
WorkingDirectory=$UDIR
EnvironmentFile=$UDIR/.env
ExecStart="${UDIR//\$/\$\$}/bin/notehop"
Restart=on-failure
NoNewPrivileges=true
ProtectSystem=full
PrivateTmp=true

[Install]
WantedBy=multi-user.target
UNIT
    ok "Wrote deploy/generated/notehop.service"
  fi
fi

# --- 8. Self-test: start it, ask it, stop it ---------------------------------------------
if [ "$DRY" = 0 ] && [ "$RUN" != docker ] && ! port_free "$PORT"; then
  warn "Something runs on port $PORT, so the new program was not tried out. If that is NoteHop, it is still the old version: stop it, then start it again (see below)."
elif [ "$DRY" = 0 ] && [ "$RUN" != docker ] && have curl; then
  hdr "Self-test"
  LOG="$(mktemp)"
  ( set -a; . ./.env; set +a; exec ./bin/notehop ) >"$LOG" 2>&1 &
  TESTPID=$!
  UP=0; for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do
    sleep 1
    kill -0 "$TESTPID" 2>/dev/null || break   # it ended: whoever answers now is another program
    if curl -fsS "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1; then UP=1; break; fi
  done
  kill "$TESTPID" 2>/dev/null || true; wait "$TESTPID" 2>/dev/null || true
  if [ "$UP" = 1 ]; then ok "NoteHop started and answered on port $PORT"; else bad "It did not answer. Log: $LOG"; tail -5 "$LOG" >&2; exit 1; fi
  rm -f "$LOG"
fi

hdr "Done"
if [ "$DRY" = 1 ]; then ok "Dry run finished: nothing was installed"; else ok "NoteHop is installed in $DIR"; fi
say ""
case "$RUN" in
  foreground) say "  ${B}Start it:${Z}   cd $(q "$DIR") && ./start.sh" ;;
  systemd)    say "  ${B}Run it as a service:${Z}"; say "    sudo cp $(q "$DIR")/deploy/generated/notehop.service /etc/systemd/system/ && sudo systemctl daemon-reload && sudo systemctl enable notehop && sudo systemctl restart notehop" ;;
  docker)     say "  ${B}Start it:${Z}   cd $(q "$DIR") && docker compose -f compose.local.yml up -d --build" ;;
  none)       say "  ${B}Start it:${Z}   cd $(q "$DIR") && ./start.sh   ${D}(or run bin/notehop with the variables in .env)${Z}" ;;
esac
say "  ${B}Open it:${Z}    $URL"
hub_closing
say ""
say "  ${B}On the internet:${Z} put nginx or Caddy in front for HTTPS (a ready example is in deploy/), then set the address with https:// in .env."
say "  Update later with ./update.sh · remove with ./uninstall.sh"
say ""
hub_offer_family
if [ "$DRY" = 0 ]; then star_prompt; fi

}
main "$@"; exit $?
