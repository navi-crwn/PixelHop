#!/usr/bin/env bash
# PixelHop: update. Run it in the folder where it is installed. --help lists the options.
APP='PixelHop'; SLUG='pixelhop'; HOP_SLUG='pixelhop'; HUB_KEY='HELINK_URL'; REPO='PixelHop'; PORT_DEFAULT=8080
# ---------------------------------------------------------------------------
# Shared helpers (the same in every HOP installer). Plain bash 3.2+, no extras.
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
# Pipes: with pipefail, "| grep -q" and "| head" can end with an error although all is well: they stop reading, and the
# program before them is cut off. So "| grep ... >/dev/null" and "| sed -n 1,9p", which read to the end.
# q PATH: quoted for a command line, for commands that are printed to be copied.
q() { printf '%q' "$1"; }
rand_hex() { if have openssl; then openssl rand -hex "$1"; else head -c "$1" /dev/urandom | od -An -v -tx1 | tr -d ' \n'; fi; }

# set_env FILE KEY VALUE: replace "KEY=" (or "#KEY=" when no line is in use) in place, or append. The new file is made
# next to FILE (same owner, group and mode) and moved over it, so FILE is never cut off half way. Anything but plain
# characters is quoted, because start.sh reads the file as shell. awk gets the value from the environment: with -v it
# would drop the backslashes. The pattern has no [[:space:]]: old versions of mawk do not know it.
set_env() {
  local f="$1" k="$2" v="$3" tmp pat
  case "$v" in *[!A-Za-z0-9_./:@,+=%-]*|'') v="\"$(printf '%s' "$v" | sed 's/[\\"$`]/\\&/g')\"" ;; esac
  tmp="$(umask 077; mktemp "$f.XXXXXX")" || return 1
  if [ -f "$f" ]; then cp -p "$f" "$tmp" 2>/dev/null || chmod 600 "$tmp"; fi
  # A line in use comes before one behind a #: that one can be a sentence about the setting.
  pat="^#? *${k}="; if grep -q "^${k}=" "$f" 2>/dev/null; then pat="^${k}="; fi
  if { if grep -qE "$pat" "$f" 2>/dev/null; then
    K="$k" V="$v" P="$pat" awk 'BEGIN{d=0; k=ENVIRON["K"]; v=ENVIRON["V"]; p=ENVIRON["P"]} { if (!d && $0 ~ p) { print k "=" v; d=1 } else print }' "$f"
  else
    { cat "$f" 2>/dev/null || true; printf '%s=%s\n' "$k" "$v"; }
  fi; } >"$tmp" && mv -f "$tmp" "$f"; then return 0; fi
  rm -f "$tmp"; return 1
}
get_env() { [ -f "$1" ] || return 0; sed -n "s/^$2=//p" "$1" 2>/dev/null | head -1 | sed -e '/^"/!b' -e 's/^"//; s/"$//; s/\\\(["$`\\]\)/\1/g'; }   # the reverse of set_env

# A program of another user, such as Docker, does not show in lsof: so knock on the port first.
port_free() {
  if (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; then return 1; fi
  if have ss; then ! ss -ltn "sport = :$1" 2>/dev/null | grep LISTEN >/dev/null
  elif have lsof; then ! lsof -nP -iTCP:"$1" -sTCP:LISTEN >/dev/null 2>&1; fi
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
step() { local msg="$1"; shift; printf ' %s…%s %s\n' "$D" "$Z" "$msg"; if [ "$DRY" = 1 ]; then say "   (dry run) $(for a in "$@"; do q "$a"; printf " "; done)"; return 0; fi; "$@" || die "Step failed: $msg"; }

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
# HOP family: an app that still runs on its own (installed before every app came with the hub) keeps working
# and updating. Say so, and offer to join a hub (install.sh asks the rest and keeps .env and the data).
hop_join_offer() {
  grep -qE "^$HUB_KEY=.+" .env 2>/dev/null && return 0
  say ""
  warn "This $APP runs on its own, without a HOP hub. It keeps working and updating."
  say "  New installs always come with the HOP hub (one HOP ID for every app), and the admin tools of every app are in"
  say "  Imperium, which needs the hub. To join one:  ./install.sh --hub existing --hub-dir /path/to/the/hub   (or --hub new)"
  if [ "$YES" = 0 ] && [ "$INTERACTIVE" = 1 ] && [ "$DRY" = 0 ] && [ -z "${NO_FAMILY:-}" ] && confirm "Join a HOP hub now?" n; then
    exec bash ./install.sh
  fi
}
main() {
# ---------------------------------------------------------------------------
# Update PixelHop (Go): backup, new code, rebuild.
# ---------------------------------------------------------------------------
FORCE=0; NOBACKUP=0
while [ $# -gt 0 ]; do
  case "$1" in
    -y|--yes) YES=1 ;; --dry-run) DRY=1 ;; --force) FORCE=1 ;; --no-backup) NOBACKUP=1 ;;
    -h|--help) say "Usage: ./update.sh [--yes] [--force] [--no-backup] [--dry-run]"
      say "  --no-backup   go on when no copy of the database can be made (then keep your own copy)"; exit 0 ;;
    *) bad "Unknown option: $1"; exit 2 ;;
  esac; shift
done
SELF_DIR="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"
cd "$SELF_DIR"
[ -f go.mod ] && [ -f .env ] || die "Run this in the folder where PixelHop is installed (go.mod and .env not both found)."
have git && [ -d .git ] || die "This folder is not a git clone, so it cannot update itself. Download the new version and run ./install.sh again."
DOCKER=0; [ -f compose.local.yml ] && DOCKER=1
[ "$DOCKER" = 0 ] && ! have go && die "Go is not installed (needed to rebuild)."

hdr "Updating PixelHop"
BEFORE="$(git describe --tags --always 2>/dev/null || git rev-parse --short HEAD)"
if [ -n "$(git status --porcelain --untracked-files=no)" ] && [ "$FORCE" = 0 ]; then
  git status --short --untracked-files=no | sed -n 1,10p
  die "You changed files here (listed above). Commit or stash them, or run ./update.sh --force."
fi
confirm "Update now? (a copy of the database is saved first)" y || { say "Nothing was changed."; exit 0; }

# A copy of the database before anything changes: the new version changes the only one there is when it starts.
# Without a copy the update stops, unless a person at the keyboard says "go on" or --no-backup was given.
no_backup() {
  warn "$1"
  if [ "$NOBACKUP" = 1 ]; then warn "Going on without a database copy (--no-backup)."; return 0; fi
  if [ "$YES" = 1 ] || [ "$INTERACTIVE" = 0 ]; then die "No database copy could be made, so nothing was changed. Free some space or make a copy yourself, then run this again; ./update.sh --no-backup goes on without one."; fi
  confirm "Continue without a database copy?" n || { say "Nothing was changed."; exit 0; }
}
# copy_plain FROM TO: the database file and its -wal file, which holds what was saved last. PixelHop may be
# writing meanwhile, so the copy counts only when both files are the same afterwards; three tries.
copy_plain() {
  local try
  for try in 1 2 3; do
    rm -f "$2" "$2-wal"
    cp "$1" "$2" || return 1
    if [ -f "$1-wal" ]; then cp "$1-wal" "$2-wal" || return 1; fi
    if cmp -s "$1" "$2" && { [ ! -f "$1-wal" ] || cmp -s "$1-wal" "$2-wal"; }; then return 0; fi
    sleep 1
  done
  echo "the database kept changing while it was copied; stop PixelHop first, or install sqlite3"; return 1
}
backup_db() {
  local dbf="$1" out why; out="backups/pixelhop-$(date +%Y%m%d-%H%M%S).db"
  if ! { mkdir -p backups && chmod 700 backups; }; then no_backup "The folder backups/ cannot be made or changed."; return 0; fi
  # The copy holds accounts and sessions: private to this user.
  if have sqlite3; then
    if ! why="$(umask 077; sqlite3 "$dbf" ".backup '$out'" 2>&1)"; then
      rm -f "$out" "$out-journal"; no_backup "Copying the database failed: ${why:-sqlite3 gave no reason}"; return 0
    fi
    if [ ! -s "$out" ] || [ "$(sqlite3 "$out" 'PRAGMA integrity_check;' 2>/dev/null)" != ok ]; then
      rm -f "$out"; no_backup "The database copy did not pass its integrity check."; return 0
    fi
  else
    if ! why="$(umask 077; copy_plain "$dbf" "$out" 2>&1)"; then
      rm -f "$out" "$out-wal"; no_backup "Copying the database failed: ${why:-cp gave no reason}"; return 0
    fi
    [ ! -f "$out-wal" ] || say "   The copy has two files that belong together: $out and $out-wal"
  fi
  ok "Database copied to $out"
}
# Where the database of the install in folder $1 is on this computer. In docker the .env has the path inside the
# container, and the file is in the folder that compose.local.yml mounts there. When that file names no folder,
# /data/... is kept as it stands: it may be a real folder here, but when no database is in it, nobody can say that
# there is none. Without PIXELHOP_DATA the server uses ./data, and /data in docker, where ./data is the same folder.
find_db() {
  local mnt data; DB_UNSURE=0
  data="$(get_env "$1/.env" PIXELHOP_DATA)" || data=""
  if [ -f "$1/compose.local.yml" ]; then case "$data" in ''|data|data/|./data|./data/) data=/data ;; esac; fi
  FOUND_DB="${data:-./data}/pixelhop.db"
  case "$FOUND_DB" in /data/*)
    mnt="$(sed -n 's#.*"\(.*\):/data".*#\1#p' "$1/compose.local.yml" 2>/dev/null | head -1)" || mnt=""
    if [ -n "$mnt" ]; then FOUND_DB="$mnt/${FOUND_DB#/data/}"; else DB_UNSURE=1; fi ;;
  esac
  case "$FOUND_DB" in /*) ;; *) FOUND_DB="$1/${FOUND_DB#./}" ;; esac
}
# A folder outside the install, or a link, can be on a disk that is not connected.
away() { [ -L "$1" ] && return 0; case "$1/" in "$2"/*) return 1 ;; esac; return 0; }
# Only a folder that can be looked into, and that is surely the right one, can show that there is no database yet.
no_db_yet() { [ "$DB_UNSURE" = 0 ] && ! away "$(dirname "$1")" "$SELF_DIR" && [ -d "$(dirname "$1")" ] && [ -x "$(dirname "$1")" ]; }
find_db "$SELF_DIR"; DBF="$FOUND_DB"
if [ "$DRY" = 1 ]; then say "   (dry run) copy $DBF to backups/"
elif [ -f "$DBF" ]; then backup_db "$DBF"
elif no_db_yet "$DBF"; then say "   No database at $DBF yet, so there is nothing to copy."
elif [ "$DB_UNSURE" = 1 ]; then no_backup "The .env says the database is $DBF, but it is not there. If that is a path inside a container, compose.local.yml does not say which folder it is on this computer."
elif [ -d "$(dirname "$DBF")" ] && [ -x "$(dirname "$DBF")" ]; then no_backup "There is no database at $DBF, where this install keeps it. If that folder is on another disk, connect it first."
else no_backup "The database $DBF cannot be reached from this account, or its disk is not connected."
fi

# running_version PORT: RUNNING is the version its status page names
running_version() { RUNNING="$(curl -fsS -m 5 "http://127.0.0.1:$1/status" 2>/dev/null | sed -n 's#.*<dd class="mono">\([^<]*\)</dd>.*#\1#p' | head -1)" && [ -n "$RUNNING" ]; }

git symbolic-ref -q HEAD >/dev/null || die "This checkout is not on a branch. Run:  git checkout main  and try again."
step "Fetching the new version" git pull --ff-only
VERSION="$(git describe --tags --always --dirty 2>/dev/null || echo dev)"
VERSION="${VERSION#v}" # as the release build does: 3.8.0, not v3.8.0
if [ "$DOCKER" = 1 ]; then
  # The image shows the version that compose.local.yml names: that of the day it was written.
  if [ "$DRY" = 0 ] && grep -q '^ *VERSION: "' compose.local.yml; then
    sed 's#^\( *VERSION: \)".*"#\1"'"$VERSION"'"#' compose.local.yml >compose.local.yml.new && cat compose.local.yml.new >compose.local.yml
    rm -f compose.local.yml.new
  fi
  step "Rebuilding and restarting (docker)" docker compose -f compose.local.yml up -d --build
  RUN_PORT="$(sed -n 's#.*"127\.0\.0\.1:\([0-9]*\):8080".*#\1#p' compose.local.yml | head -1)"
  # The status page names the version, so an answer of the old container does not count.
  if [ "$DRY" = 0 ] && [ -n "$RUN_PORT" ] && have curl; then
    UP=0; for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30; do
      if running_version "$RUN_PORT" && [ "$RUNNING" = "$VERSION" ]; then UP=1; break; fi
      sleep 1
    done
    [ "$UP" = 1 ] || die "The new version does not answer on port $RUN_PORT. See why:  cd $(q "$SELF_DIR") && docker compose -f compose.local.yml logs --tail 50"
    ok "The new version answers on port $RUN_PORT"
  fi
else
  step "Rebuilding" env CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/navi-crwn/pixelhop/internal/app.Version=$VERSION" -o bin/pixelhop ./cmd/pixelhop
fi
AFTER="$(git describe --tags --always 2>/dev/null || git rev-parse --short HEAD)"
hdr "Done"
ok "PixelHop updated: $BEFORE → $AFTER"
if [ "$DOCKER" = 0 ]; then
  RUN_PORT="$(get_env .env PIXELHOP_ADDR)"; RUN_PORT="${RUN_PORT##*:}"
  if have systemctl && systemctl is-active --quiet pixelhop 2>/dev/null; then warn "The old version still runs until you restart it:  sudo systemctl restart pixelhop"
  elif [ "$DRY" = 0 ] && ! port_free "${RUN_PORT:-8080}"; then warn "The old version still runs. Stop it (Ctrl+C where it runs), then:  cd $(q "$SELF_DIR") && ./start.sh"
  else say "  Start it:  cd $(q "$SELF_DIR") && ./start.sh"; fi
fi

hop_join_offer
}
main "$@"; exit $?
