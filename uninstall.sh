#!/usr/bin/env bash
# PixelHop: uninstall. Run it in the folder where it is installed. --help lists the options.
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
    else warn "Could not take $APP off the hub in $hd. Run:  cd $(q "$hd") && php artisan hop:app-remove $HOP_SLUG"; fi
  elif grep -qE "^$HUB_KEY=.+" .env 2>/dev/null; then
    say "  At the hub ($(get_env .env "$HUB_KEY")), take $APP off the list: Admin → Apps → Turn off, or there:  php artisan hop:app-remove $HOP_SLUG"
  fi
}
main() {
# ---------------------------------------------------------------------------
# Uninstall PixelHop (Go). By default only the built program and scripts go.
# Your data goes only if you say so.
# ---------------------------------------------------------------------------
PURGE=0
while [ $# -gt 0 ]; do
  case "$1" in
    -y|--yes) YES=1 ;; --dry-run) DRY=1 ;; --purge) PURGE=1 ;;
    -h|--help) say "Usage: ./uninstall.sh [--purge] [--yes] [--dry-run]"; say "  --purge  also delete .env, the database and uploaded files (asks you to type the site name)"; exit 0 ;;
    *) bad "Unknown option: $1"; exit 2 ;;
  esac; shift
done
SELF_DIR="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"
cd "$SELF_DIR"
[ -f go.mod ] || die "Run this from the PixelHop folder (go.mod not found here)."
hdr "Uninstalling PixelHop from $SELF_DIR"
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
find_db "$SELF_DIR"; DATADIR="$(dirname "$FOUND_DB")"
[ "$DB_UNSURE" = 0 ] || DATADIR=""   # nobody can say which folder it is: name none, delete none
[ -z "$DATADIR" ] || ! [ -d "$DATADIR" ] || ! [ -x "$DATADIR" ] || DATADIR="$(cd "$DATADIR" && pwd -P)"
LISTS="$(mktemp -d)"; trap 'rm -rf "$LISTS"' EXIT

# known DIR: the uploads and photos the database lists, when sqlite3 is here to ask it. Without it the names must do.
known() {
  have sqlite3 || return 0
  sqlite3 -readonly "$1/pixelhop.db" "SELECT 'K images/'||key_full FROM images WHERE backend='local' UNION ALL SELECT 'K images/'||key_thumb FROM images WHERE backend='local' UNION ALL SELECT 'K images/'||avatar_key FROM users WHERE avatar_key<>''" 2>/dev/null || true
}
# scan DIR: what is in the data folder, a line each: "O file" for a file PixelHop made, "D folder" for a folder it made
# for such a file, "F name" for everything else. DIR can be a whole disk with other things on it, and what is in
# images/2024/05/12 can be somebody's own photos. So a file is ours only when the database lists it, or when place and
# name are right: an upload ends in six random letters and has its small picture next to it. Links are not followed.
scan() {
  ( cd "$1" || exit 1
    ls -A | LC_ALL=C awk '
      /^pixelhop\.db(-wal|-shm|-journal)?$/ || /^\.write-test-[0-9]+$/ { print "O " $0; next }
      !/^(images|uploads|tmp|tessdata)$/ { print "F " $0 }' || exit 1
    { known . ; for d in images uploads tmp tessdata; do
        if [ -d "$d" ] && [ ! -L "$d" ]; then find "$d" ! -type d || exit 1; elif [ -e "$d" ] || [ -L "$d" ]; then echo "F $d"; fi
      done; } | LC_ALL=C awk '
      /^F / { print; next }
      /^K / { listed[substr($0, 3)] = 1; next }
      { all[++n] = $0; there[$0] = 1 }
      END {
        r = "[a-km-zA-HJ-NP-Z2-9]"; r = r r r r r r
        for (i = 1; i <= n; i++) {
          f = all[i]; b = f; sub(/\.part$/, "", b); mine = 0
          if (b in listed) mine = 1
          else if (b ~ /^images\/[0-9][0-9][0-9][0-9]\/[0-9][0-9]\/[0-9][0-9]\/[A-Za-z0-9_-]+\.[a-z0-9]+$/) {
            id = b; sub(/\.[a-z0-9]+$/, "", id); small = sub(/_thumb$/, "", id)
            if (id ~ ("[/-]" r "$")) {
              if (small) { k = split("jpg png gif webp bmp mp4 webm pdf", ext, " "); for (e = 1; e <= k; e++) if ((id "." ext[e]) in there) mine = 1 }
              else mine = ((id "_thumb.jpg") in there) || ((id "_thumb.png") in there)
            }
          }
          else if (b ~ /^images\/avatars\/[0-9]+-[A-Za-z0-9_-]+\.jpg$/) mine = 1
          else if (b ~ /^images\/variants\/[A-Za-z0-9_-]+\/[0-9]+x[0-9]+-[a-z]*-q[0-9]+\.[a-z0-9]+$/) mine = 1
          else if (f ~ /^uploads\/[A-Za-z0-9_-]+(\.json)?$/) mine = length(f) == (f ~ /\.json$/ ? 35 : 30)
          else if (f ~ /^tmp\/(media|opt|up)-[0-9]+(\/|$)/) mine = 1
          else if (b ~ /^tessdata\/[a-z_]+\.traineddata\.gz$/) mine = 1
          print (mine ? "O " : "F ") f
          if (mine) while (match(f, /\/[^\/]*$/)) { f = substr(f, 1, RSTART - 1); if (f in dir) break; dir[f] = 1; print "D " f }
        }
      }' )
}
lines() { sed -n "s/^$1 //p" "$LISTS/data"; }
# some WHAT: the first eight names, a line each, and how many more there are
some() { local n; n="$(lines "$1" | wc -l | tr -d ' ')"; lines "$1" | sed -n '1,8s/^/      /p'; [ "$n" -le 8 ] || say "      … and $((n - 8)) more"; }

# What install.sh and update.sh make here, by name: a file of yours in one of these folders stays.
PROGRAM=(); for f in bin/pixelhop start.sh compose.local.yml compose.local.yml.old deploy/generated/pixelhop.service; do [ ! -e "$f" ] || PROGRAM+=("$f"); done
SETTINGS=(); for f in .env .env.backup-*; do [ ! -f "$f" ] || SETTINGS+=("$f"); done
COPIES=(); for f in backups/pixelhop-[0-9]*.db* backups/pixelhop-before-hub-*.db*; do [ ! -f "$f" ] || COPIES+=("$f"); done

: >"$LISTS/data"; DATA_NOTE=""
if [ "$PURGE" = 1 ]; then
  if [ -z "$DATADIR" ]; then
    DATA_NOTE="Your data was not deleted, and .env stays: it says the data is in /data, and compose.local.yml does not say which folder that is on this computer. If it is a docker volume, see:  docker volume ls"
  elif [ -f "$DATADIR/pixelhop.db" ]; then
    scan "$DATADIR" >"$LISTS/data" 2>/dev/null && [ -w "$DATADIR" ] || die "This account cannot read and change everything in $DATADIR, so nothing was changed. Run this as the owner of that folder, or with sudo."
  elif [ -d "$DATADIR" ] && { [ ! -r "$DATADIR" ] || [ ! -x "$DATADIR" ]; }; then
    die "This account cannot look into $DATADIR, so nothing was changed. Run this as the owner of that folder, or with sudo."
  elif [ "$DATADIR" != "$SELF_DIR/data" ]; then
    DATA_NOTE="There is no database in $DATADIR, so nothing there is deleted. If it is on another disk, connect that disk and run this again."
  fi
  # .env is the only place that says where the data is: it goes last, and only together with the data
  [ -z "$DATA_NOTE" ] || SETTINGS=()
fi

say "  Will remove:     ${PROGRAM[*]:-(the program is not here any more)}  (and stop the docker container, if there is one)"
if [ "$PURGE" = 1 ]; then
  say "  ${R}Will also delete your data:${Z}"
  for f in ${SETTINGS[@]+"${SETTINGS[@]}"} ${COPIES[@]+"${COPIES[@]}"}; do say "      $f"; done
  if [ -n "$(lines O | head -1)" ]; then
    say "    in $DATADIR:"
    for f in $(lines O | grep '^pixelhop\.db'); do say "      $f"; done
    for d in images uploads tmp tessdata; do n="$(lines O | grep -c "^$d/" || true)"; [ "$n" = 0 ] || say "      $d/: $n files made by PixelHop"; done
  fi
  if [ "$DATADIR" != "$(pwd -P)" ] && [ -n "$(lines F | head -1)" ]; then say "  Stays in $DATADIR, because PixelHop did not make it:"; some F; fi
  [ -z "$DATA_NOTE" ] || warn "$DATA_NOTE"
  [ "$(get_env .env PIXELHOP_STORAGE)" != s3 ] || warn "Files in your S3 bucket $(get_env .env S3_BUCKET) stay. Delete them there."
else
  say "  Will keep:       .env  ${DATADIR:-the data folder} (database and files)  backups/   (run with --purge to remove them too)"
fi
proceed "Continue?" || { say "Nothing was changed."; exit 0; }
if [ "$PURGE" = 1 ] && [ "$YES" = 0 ]; then
  NAME="$(get_env .env PIXELHOP_SITE_NAME 2>/dev/null || echo 'PixelHop')"; NAME="${NAME:-PixelHop}"
  ask CONFIRM_NAME "Type the site name ($NAME) to confirm deleting your data" ""
  [ "$CONFIRM_NAME" = "$NAME" ] || die "Not confirmed: nothing was changed."
fi
hop_leave_hub
rm_() { local p; for p in "$@"; do if [ "$DRY" = 1 ]; then say "   (dry run) rm $(q "$p")"; else rm -f "$p" && ok "Removed $p"; fi; done; }
# rmdir_ FOLDER: only when it is empty, and never the root or your home folder. A disk of its own cannot be removed this way.
rmdir_() {
  [ -d "$1" ] && [ ! -L "$1" ] || return 0
  case "$(cd "$1" && pwd -P)" in /|"$(cd "${HOME:-/}" 2>/dev/null && pwd -P)"|"$(pwd -P)") return 0 ;; esac
  if [ "$DRY" = 1 ]; then say "   (dry run) rmdir $(q "$1")   (if it is empty by then)"; elif rmdir "$1" 2>/dev/null; then ok "Removed the empty folder $1"; fi
}
if [ -f compose.local.yml ] && have docker; then
  if [ "$DRY" = 1 ]; then say "   (dry run) docker compose down"; else docker compose -f compose.local.yml down >/dev/null 2>&1 && ok "Stopped the docker container"; fi
fi
if have systemctl && systemctl list-unit-files 2>/dev/null | grep '^pixelhop.service' >/dev/null; then
  warn "A systemd service named pixelhop is installed. Remove it yourself:  sudo systemctl disable --now pixelhop && sudo rm /etc/systemd/system/pixelhop.service && sudo systemctl daemon-reload"
fi
rm_ ${PROGRAM[@]+"${PROGRAM[@]}"}; rmdir_ bin; rmdir_ deploy/generated
if [ "$PURGE" = 1 ]; then
  rm_ ${COPIES[@]+"${COPIES[@]}"}; rmdir_ backups
  if [ -n "$(lines O | head -1)" ]; then
    if [ "$DRY" = 1 ]; then say "   (dry run) delete the $(lines O | wc -l | tr -d ' ') files of PixelHop in $DATADIR, then its folders that are empty"
    else
      lines O | tr '\n' '\0' | (cd "$DATADIR" && xargs -0 rm -f) 2>/dev/null || true
      { lines D; printf '%s\n' images/avatars images/variants images uploads tmp tessdata; } | LC_ALL=C sort -ru | tr '\n' '\0' | (cd "$DATADIR" && xargs -0 -n 50 rmdir) 2>/dev/null || true
      scan "$DATADIR" >"$LISTS/data" 2>/dev/null || true
      if [ -n "$(lines O | head -1)" ]; then
        bad "These files could not be deleted, so .env stays too:"; some O
        die "Run this again as the owner of $DATADIR, or with sudo."
      fi
      ok "Deleted the database and the uploads in $DATADIR"
    fi
    rmdir_ "$DATADIR"
    if [ "$DRY" = 0 ] && [ "$DATADIR" != "$(pwd -P)" ] && [ -n "$(lines F | head -1)" ]; then say "  Still in $DATADIR, because PixelHop did not make it:"; some F; fi
  elif [ -n "$DATADIR" ] && [ -z "$DATA_NOTE" ]; then rmdir_ "$DATADIR"
  fi
  rm_ ${SETTINGS[@]+"${SETTINGS[@]}"}
  [ -z "$DATA_NOTE" ] || warn "$DATA_NOTE"
fi
hdr "Done"
if [ "$DRY" = 1 ]; then ok "Dry run finished: nothing was removed"; else ok "PixelHop was removed from this folder."; fi
say "  The folder itself ($SELF_DIR) is still here, with the source code and anything of yours in it. Look into it, then delete it yourself."

}
main "$@"; exit $?
