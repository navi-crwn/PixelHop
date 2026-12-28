#!/usr/bin/env bash
# uninstall.sh: --purge removes what PixelHop made and leaves everything else in the same folders alone.
# Runs in a scratch folder with stand-ins for docker, systemctl, php and curl. PURGE_SCRIPT tries another uninstall.sh.
set -eu
root=$(cd "$(dirname "$0")/.." && pwd); script=${PURGE_SCRIPT:-$root/uninstall.sh}
tmp=$(mktemp -d); trap 'chmod -R u+rwx "$tmp"; rm -rf "$tmp"' EXIT
bad=0
check() { local what="$1"; shift; if "$@" >/dev/null 2>&1; then echo "ok   $what"; else echo "FAIL $what"; sed 's/^/     /' "$tmp/log"; bad=1; fi; }
not() { ! "$@"; }
gone() { local p; for p in "$@"; do [ ! -e "$p" ] || return 1; done; }
there() { local p; for p in "$@"; do [ -e "$p" ] || return 1; done; }
file() { mkdir -p "$(dirname "$1")"; echo x >"$1"; }

mkdir -p "$tmp/bin"
for c in docker systemctl php curl; do printf '#!/bin/sh\nexit 1\n' >"$tmp/bin/$c"; chmod +x "$tmp/bin/$c"; done
printf '#!/bin/sh\nexit 1\n' >"$tmp/bin/sqlite3"; chmod +x "$tmp/bin/sqlite3"   # as on a computer without it
sql="$(command -v sqlite3 || true)"

up=images/2026/12/27; token=AbCdEfGhIjKlMnOpQrSt_-; token8=${token}ABCDEFGH
ours() {   # ours DIR: what a server that ran for a while leaves in its data folder
  file "$1/pixelhop.db"; file "$1/pixelhop.db-wal"; file "$1/pixelhop.db-shm"
  file "$1/$up/summer-evening-aB3dEf.jpg"; file "$1/$up/summer-evening-aB3dEf_thumb.jpg"
  file "$1/$up/xY7zKm.webp"; file "$1/$up/xY7zKm_thumb.png"; file "$1/$up/qRs8Tu.mp4"; file "$1/$up/qRs8Tu_thumb.jpg"
  file "$1/images/variants/xY7zKm/400x0-cover-q82.webp"; file "$1/images/avatars/3-Ab_dE-12.jpg"
  file "$1/uploads/$token"; file "$1/uploads/$token.json"; file "$1/tmp/media-12345/clean.mp4"; file "$1/tmp/up-998"
  file "$1/tessdata/ind.traineddata.gz"
}
theirs() {   # theirs DIR: somebody's own files, some of them in the same folders
  file "$1/holiday/beach.jpg"; file "$1/letter to mum.txt"; file "$1/.hidden"; file "$1/pixelhop.db.mine"
  file "$1/images/logo.png"; file "$1/$up/beach.jpg"; file "$1/$up/family-dinner.jpg"; file "$1/images/2024/05/12/DSC-100234.jpg"
  file "$1/uploads/tax 2025.pdf"; file "$1/tmp/notes.txt"
}
kept() { there "$1/holiday/beach.jpg" "$1/letter to mum.txt" "$1/.hidden" "$1/pixelhop.db.mine" "$1/images/logo.png" "$1/$up/beach.jpg" \
  "$1/$up/family-dinner.jpg" "$1/images/2024/05/12/DSC-100234.jpg" "$1/uploads/tax 2025.pdf" "$1/tmp/notes.txt"; }
clean() { gone "$1/pixelhop.db" "$1/pixelhop.db-wal" "$1/pixelhop.db-shm" "$1/$up/summer-evening-aB3dEf.jpg" "$1/$up/summer-evening-aB3dEf_thumb.jpg" \
  "$1/$up/xY7zKm.webp" "$1/$up/qRs8Tu.mp4" "$1/images/variants" "$1/images/avatars" "$1/uploads/$token" "$1/uploads/$token.json" "$1/tmp/media-12345" "$1/tmp/up-998" "$1/tessdata"; }
install() {  # install FOLDER SETTING...: an install there, with these lines in .env
  app="$1"; shift; chmod -R u+rwx "$tmp/w" 2>/dev/null || true; rm -rf "$tmp/w"; mkdir -p "$app" "$tmp/w/home"
  cp "$script" "$app/uninstall.sh"; file "$app/go.mod"; file "$app/bin/pixelhop"; file "$app/start.sh"
  file "$app/deploy/generated/pixelhop.service"; file "$app/backups/pixelhop-20261227-101500.db"
  : >"$app/.env"; for l in "$@"; do printf '%s\n' "$l" >>"$app/.env"; done; file "$app/.env.backup-20261227101500"
}
run() { rc=0; (cd "$app" && PATH="$tmp/bin:$PATH" HOME="$tmp/w/home" bash ./uninstall.sh --yes "$@" </dev/null) >"$tmp/log" 2>&1 || rc=$?; }
says() { grep -qF -- "$1" "$tmp/log"; }

disk="$tmp/w/my disk"
install "$tmp/w/app" "PIXELHOP_DATA=\"$disk\""; ours "$disk"; theirs "$disk"; file "$app/backups/taxes.zip"; file "$app/bin/mine"
run --purge --dry-run
check "a dry run removes nothing" there "$disk/pixelhop.db" "$disk/$up/xY7zKm.webp" "$app/.env" "$app/start.sh" "$app/backups/pixelhop-20261227-101500.db"
run --purge
check "files of others next to the database stay" kept "$disk"
check "what PixelHop made there is gone" clean "$disk"
check "the settings, the copies and the program are gone" gone "$app/.env" "$app/.env.backup-20261227101500" "$app/backups/pixelhop-20261227-101500.db" "$app/bin/pixelhop" "$app/start.sh" "$app/deploy/generated"
check "your files in backups/ and bin/ stay" there "$app/backups/taxes.zip" "$app/bin/mine"
check "it ends well" [ "$rc" = 0 ]
check "it names the folder, what goes and what stays" eval 'says "in $disk:" && says "images/: 8 files" && says "PixelHop did not make" && says "letter to mum.txt"'

install "$tmp/w/app" "PIXELHOP_DATA=\"$disk\""; ours "$disk"; run --purge
check "a data folder with nothing else in it is gone" gone "$disk"

install "$tmp/w/my apps/pixel hop" "PIXELHOP_DATA=files/db"; ours "$app/files/db"; file "$app/files/mine.txt"; file "$app/db/mine.txt"; run --purge
check "a relative folder, in an install with a space in its name" eval 'gone "$app/files/db" && there "$app/files/mine.txt" "$app/db/mine.txt" "$app/go.mod"'

for line in "PIXELHOP_DATA=" "X=y"; do
  install "$tmp/w/app" "$line"; ours "$app/data"; file "$app/mine.txt"; run --purge
  check "no folder in the settings ($line): the data folder of the install" eval 'gone "$app/data" && there "$app/mine.txt" "$app/go.mod" "$app/uninstall.sh"'
done

install "$tmp/w/app" "PIXELHOP_DATA=."; ours "$app"; run --purge
check "the install itself as the data folder" eval 'clean "$app" && there "$app/go.mod" "$app/uninstall.sh"'

install "$tmp/w/app" "PIXELHOP_DATA=$tmp/w/home"; ours "$tmp/w/home"; run --purge
check "your home folder stays, also when it is empty then" eval 'clean "$tmp/w/home" && there "$tmp/w/home"'

install "$tmp/w/app" "PIXELHOP_DATA=$disk"; theirs "$disk"; run --purge
check "a folder without the database: nothing there goes, and .env stays" eval 'kept "$disk" && there "$app/.env" && says "no database in"'

install "$tmp/w/app" "PIXELHOP_DATA=$disk"; ours "$disk"; mkdir -p "$tmp/w/photos"; file "$tmp/w/photos/$token"; mv "$disk/uploads" "$tmp/w/old"; ln -s "$tmp/w/photos" "$disk/uploads"; run --purge
check "a link is not followed" there "$tmp/w/photos/$token" "$disk/uploads"

if [ "$(id -u)" != 0 ]; then
  install "$tmp/w/app" "PIXELHOP_DATA=$disk"; ours "$disk"; chmod a-w "$disk/$up"; run --purge
  check "files it may not delete: it says so, and .env stays" eval '[ "$rc" != 0 ] && there "$app/.env" && says "could not be deleted"'
  install "$tmp/w/app" "PIXELHOP_DATA=$disk"; ours "$disk"; chmod a-w "$disk"; run --purge
  check "a folder it may not change: nothing is touched" eval '[ "$rc" != 0 ] && there "$app/.env" "$app/bin/pixelhop" "$disk/$up/xY7zKm.webp"'
fi

if [ -n "$sql" ]; then   # the database knows its files, whatever they are called
  rm "$tmp/bin/sqlite3"; install "$tmp/w/app" "PIXELHOP_DATA=$disk"; mkdir -p "$disk"; theirs "$disk"
  "$sql" "$disk/pixelhop.db" "CREATE TABLE images (backend TEXT, key_full TEXT, key_thumb TEXT); CREATE TABLE users (avatar_key TEXT);
    INSERT INTO images VALUES ('local','2019/01/02/old name.jpg','2019/01/02/old name_t.jpg'), ('s3','2024/05/12/DSC-100234.jpg','x'); INSERT INTO users VALUES ('');"
  file "$disk/images/2019/01/02/old name.jpg"; file "$disk/images/2019/01/02/old name_t.jpg"; run --purge
  check "files the database lists go, whatever their name" eval 'gone "$disk/images/2019" "$disk/pixelhop.db" && kept "$disk"'
fi

install "$tmp/w/app" "PIXELHOP_DATA=$disk"; ours "$disk"; mkdir -p "$disk/many"
(cd "$disk" && i=0; while [ $i -lt 3000 ]; do : >"a file of somebody else with quite a long name $i"; i=$((i+1)); done)
printf '#!/bin/sh\necho "pixelhop.service enabled"; i=0; while [ $i -lt 20000 ]; do echo "other-$i.service enabled enabled" || exit 1; i=$((i+1)); done\n' >"$tmp/bin/systemctl"; run --purge
check "thousands of files of others: it goes through, and names some" eval '[ "$rc" = 0 ] && gone "$disk/pixelhop.db" "$app/.env" && says "and 2993 more"'
check "a computer with many services: it still tells of the one of PixelHop" says "A systemd service named pixelhop is installed"
printf '#!/bin/sh\nexit 1\n' >"$tmp/bin/systemctl"

install "$tmp/w/app" "PIXELHOP_DATA=$disk"; ours "$disk"; run
check "without --purge the data and the settings stay" there "$app/.env" "$disk/pixelhop.db" "$disk/$up/xY7zKm.webp" "$app/backups/pixelhop-20261227-101500.db"
exit $bad
