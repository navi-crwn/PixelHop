#!/usr/bin/env bash
# install.sh run again over an install: the port, the files, the name and the hub stay, unless a flag says otherwise.
# Runs in a scratch folder with stand-ins for go, git, php, docker and curl. Nothing is downloaded and no hub is asked.
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
bad=0
check() { if [ "$2" = 1 ]; then echo "ok   $1"; else echo "FAIL $1"; sed 's/^/     /' "$tmp/log"; bad=1; fi; }
is() { if "$@" >/dev/null 2>&1; then echo 1; else echo 0; fi; }
stub() { printf '#!/bin/sh\n%s\n' "$2" >"$tmp/bin/$1"; chmod +x "$tmp/bin/$1"; }
secret=0123456789012345678901234567890123456789

# reading a settings file that is not there yet must not end a script
for f in install.sh update.sh uninstall.sh; do
  sed -n '/^get_env()/p' "$root/$f" >"$tmp/log"
  check "$f reads a missing .env as empty" "$([ "$(bash -c 'set -eu -o pipefail; . "$1"; x="$(get_env "$2/none" KEY)"; echo "goes on:$x"' _ "$tmp/log" "$tmp")" = goes\ on: ] && echo 1 || echo 0)"
  # a sentence about a setting stays; the line that is in use gets the new value
  sed -n '/^set_env()/,/^}/p' "$root/$f" >"$tmp/set"
  printf '# KEY=off goes without it\nKEY=true\n' >"$tmp/env"; printf '# KEY=off goes without it\nKEY=false\n' >"$tmp/want"
  bash -c 'set -eu -o pipefail; . "$1"; set_env "$2" KEY false' _ "$tmp/set" "$tmp/env" >"$tmp/log" 2>&1 || true; cat "$tmp/env" >>"$tmp/log"
  check "$f changes the line in use, not the comment above it" "$(is cmp "$tmp/env" "$tmp/want")"
  printf 'A=1\n#KEY=old\nB=2\n' >"$tmp/env"; printf 'A=1\nKEY=new\nB=2\n' >"$tmp/want"
  bash -c 'set -eu -o pipefail; . "$1"; set_env "$2" KEY new' _ "$tmp/set" "$tmp/env" >"$tmp/log" 2>&1 || true; cat "$tmp/env" >>"$tmp/log"
  check "$f switches a setting behind a # on in its place" "$(is cmp "$tmp/env" "$tmp/want")"
done

# Ports of its own for each run: tests of other programs run at the same time on the same computer.
taken() { (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }
while :; do
  hub=$((20000 + RANDOM % 9900)); app=$((hub + 1)) moved=$((hub + 11)) dock=$((hub + 21)) new=$((hub + 31))
  taken $hub || taken $app || taken $moved || taken $dock || taken $new || break
done

installed() {   # an install that belongs to the hub in $tmp/hub and runs on port $app
  rm -rf "$tmp/bin" "$tmp/app" "$tmp/hub" "$tmp/hel-hub"; mkdir -p "$tmp/bin" "$tmp/app/bin" "$tmp/hub" "$tmp/store"
  echo "the database" >"$tmp/store/pixelhop.db"
  stub go 'echo go version go1.99.0 linux/amd64'; stub curl 'echo "$*" >>"'"$tmp"'/asked"'; stub docker :
  stub git 'case "$*" in *clone*) echo "$*" >>"'"$tmp"'/cloned"; exit 1;; esac; echo v1'
  stub php 'echo "$*" >>"'"$tmp"'/php"; case "$*" in *list*) echo "hop:app-add x";; *) echo '"$secret"';; esac'
  stub sqlite3 'case "$2" in .backup*) to=$(printf %s "${2#.backup }" | tr -d "\047"); cp "$1" "$to";; *) echo ok;; esac'
  printf '#!/bin/sh\nsleep 5\n' >"$tmp/app/bin/pixelhop"; chmod +x "$tmp/app/bin/pixelhop"
  cp "$root/install.sh" "$tmp/app/"; echo 'module x' >"$tmp/app/go.mod"
  echo 'APP_URL=http://localhost:'"$hub"'' >"$tmp/hub/.env"; : >"$tmp/hub/artisan"; rm -f "$tmp/asked" "$tmp/cloned" "$tmp/php"
  cat >"$tmp/app/.env" <<ENV
PIXELHOP_ADDR=0.0.0.0:$app
PIXELHOP_DATA=$tmp/store
PIXELHOP_BASE_URL=http://localhost:$app
PIXELHOP_SITE_NAME="My pictures"
PIXELHOP_ADMIN_EMAIL=admin@example.com
HELINK_URL=http://localhost:$hub
HELINK_SSO_SECRET=$secret
HOP_HUB_DIR=$tmp/hub
ENV
}
again() { rc=0; (cd "$tmp/app" && PATH="$tmp/bin:$PATH" PHP_BIN=php HOME="$tmp" bash ./install.sh --yes --no-star "$@" </dev/null) >"$tmp/log" 2>&1 || rc=$?; }
has() { grep -qxF "$1" "$tmp/app/.env"; }

installed; cp "$tmp/app/.env" "$tmp/before"; again
check "again with no flags: works" "$([ "$rc" = 0 ] && echo 1 || echo 0)"
check "no second hub is installed" "$([ ! -e "$tmp/cloned" ] && [ ! -e "$tmp/hel-hub" ] && echo 1 || echo 0)"
check "the hub hears the port that is really used" "$(is grep -q -- 'hop:app-add pixelhop --url http://localhost:'"$app"' .*--port '"$app"'' "$tmp/php")"
check "the self-test asks that port" "$(is grep -q ':'"$app"'/healthz' "$tmp/asked")"
check "the settings are the same as before" "$(is cmp "$tmp/before" "$tmp/app/.env")"
check "the summary names the site and the folder of the files" "$(grep -q "Data  *$tmp/store" "$tmp/log" && is grep -q 'Site name  *My pictures' "$tmp/log" || echo 0)"

installed; rm -r "$tmp/hub"; again
check "a hub on another computer: kept, with its secret" "$([ "$rc" = 0 ] && [ ! -e "$tmp/cloned" ] && has HELINK_URL=http://localhost:$hub && has "HELINK_SSO_SECRET=$secret" && echo 1 || echo 0)"

installed; rm -r "$tmp/hub"; sed -i.bak 's/^HELINK_SSO_SECRET=.*/HELINK_SSO_SECRET=/' "$tmp/app/.env"; again
check "a hub without a secret: says what to do, changes nothing" "$([ "$rc" = 1 ] && [ ! -e "$tmp/cloned" ] && is grep -q 'at least 32 characters' "$tmp/log" || echo 0)"

installed; again --port $moved
check "--port moves the server, its address and what the hub knows" "$([ "$rc" = 0 ] && has PIXELHOP_ADDR=0.0.0.0:$moved && has PIXELHOP_BASE_URL=http://localhost:$moved && is grep -q -- '--port '"$moved"'' "$tmp/php" || echo 0)"

installed; printf 'services:\n    ports:\n      - "127.0.0.1:'"$dock"':8080"\n    volumes:\n      - "%s/store:/data"\n' "$tmp" >"$tmp/app/compose.local.yml"
sed -i.bak -e 's#^PIXELHOP_ADDR=.*#PIXELHOP_ADDR=:8080#' -e 's#^PIXELHOP_DATA=.*#PIXELHOP_DATA=/data#' "$tmp/app/.env"; again
check "docker: stays docker, on its port and with its folder" "$([ "$rc" = 0 ] && has PIXELHOP_ADDR=:8080 && has PIXELHOP_DATA=/data && grep -q '127.0.0.1:'"$dock"':8080' "$tmp/app/compose.local.yml" && is grep -q "$tmp/store:/data" "$tmp/app/compose.local.yml" || echo 0)"

installed; sed -i.bak '/^HELINK_/d;/^HOP_HUB/d' "$tmp/app/.env"; again --hub existing --hub-dir "$tmp/hub"
check "an install without a hub can still join one" "$([ "$rc" = 0 ] && has HELINK_URL=http://localhost:$hub && has "HELINK_SSO_SECRET=$secret" && echo 1 || echo 0)"

# a first install in an empty folder, then again: nothing may change the second time, whatever is in the name
installed; rm "$tmp/app/.env"; name='Mia & Tom'"'"'s "best" $5 \o/ `date` #1'
again --hub existing --hub-dir "$tmp/hub" --port $app --name "$name" --data "$tmp/store"
check "first install" "$([ "$rc" = 0 ] && [ ! -e "$tmp/cloned" ] && has PIXELHOP_ADDR=127.0.0.1:$app && has "PIXELHOP_DATA=$tmp/store" && has PIXELHOP_BASE_URL=http://localhost:$app && has HELINK_URL=http://localhost:$hub && has "HELINK_SSO_SECRET=$secret" && has "HOP_HUB_DIR=$tmp/hub" && echo 1 || echo 0)"
name_read() { (set -a; . "$tmp/app/.env"; set +a; printf '%s' "$PIXELHOP_SITE_NAME"); }
check "the name with odd characters reaches the program as it was typed" "$([ "$(name_read 2>>"$tmp/log")" = "$name" ] && echo 1 || echo 0)"
cp "$tmp/app/.env" "$tmp/before"; again
check "again after a first install: the same settings and the same name" "$([ "$rc" = 0 ] && cmp "$tmp/before" "$tmp/app/.env" >>"$tmp/log" 2>&1 && grep -qF "Site name   $name" "$tmp/log" && echo 1 || echo 0)"
check "the settings stay private" "$([ "$(ls -l "$tmp/app/.env" | cut -c1-10)" = -rw------- ] && [ -z "$(ls -A "$tmp/app" | grep '^\.env\..')" ] && echo 1 || echo 0)"

installed; printf 'HELINK_URL=http://localhost:'"$hub"'\nHELINK_SSO_SECRET=%s\n' "$secret" >"$tmp/app/.env"; again
check "a short .env with only the hub: works, on the usual port and folder" "$([ "$rc" = 0 ] && [ ! -e "$tmp/cloned" ] && has HELINK_URL=http://localhost:$hub && grep -q "(port 8080)" "$tmp/log" && grep -q "Data  *$tmp/app/data" "$tmp/log" && echo 1 || echo 0)"

# the first install in an empty folder, started from a download, then twice again: for every way to run
for how in foreground systemd docker; do
  installed; rm -r "$tmp/app" "$tmp/store"; mkdir -p "$tmp/app" "$tmp/get"; rm -rf "$tmp/new"; cp "$root/install.sh" "$tmp/app/"
  stub git 'case "$*" in *clone*) for d; do :; done; mkdir -p "$d/bin"; echo module x >"$d/go.mod"; printf "#!/bin/sh\nsleep 5\n" >"$d/bin/pixelhop"; chmod +x "$d/bin/pixelhop";; *) echo v1;; esac'
  again --dir "$tmp/new" --run "$how" --port $new --name "Tom & Mia" --hub existing --hub-dir "$tmp/hub"
  env="$tmp/new/.env"; port=127.0.0.1:$new; data="$tmp/new/data"
  if [ "$how" = docker ]; then port=:8080; data=/data; fi
  check "$how: first install in an empty folder" "$([ "$rc" = 0 ] && grep -qxF "PIXELHOP_ADDR=$port" "$env" && grep -qxF "PIXELHOP_DATA=$data" "$env" && grep -qxF "HELINK_SSO_SECRET=$secret" "$env" && echo 1 || echo 0)"
  echo "the database" >"$tmp/new/data/pixelhop.db"
  chown --reference="$tmp/new/data" "$tmp/new/data/pixelhop.db" 2>/dev/null || true   # the server owns what it makes
  find "$tmp/new" -type f ! -path '*/bin/*' -exec cksum {} + | sort >"$tmp/before"
  again --dir "$tmp/new" --run "$how" --port $new --name "Tom & Mia" --hub existing --hub-dir "$tmp/hub"
  check "$how: again with the same answers changes nothing" "$([ "$rc" = 0 ] && find "$tmp/new" -type f ! -path '*/bin/*' -exec cksum {} + | sort | diff "$tmp/before" - >>"$tmp/log" && echo 1 || echo 0)"
  again --dir "$tmp/new"
  check "$how: again with -y alone changes nothing" "$([ "$rc" = 0 ] && find "$tmp/new" -type f ! -path '*/bin/*' -exec cksum {} + | sort | diff "$tmp/before" - >>"$tmp/log" && echo 1 || echo 0)"
done

# never an empty database next to the one that is there
installed; mv "$tmp/store" "$tmp/away"; again
check "the disk with the files is not connected: stops, makes nothing" "$([ "$rc" = 1 ] && [ ! -e "$tmp/store" ] && is grep -q 'on another disk' "$tmp/log" || echo 0)"
mkdir "$tmp/store"; again
check "only its empty mount point is there: stops" "$([ "$rc" = 1 ] && [ -z "$(ls -A "$tmp/store")" ] && is grep -q 'on another disk' "$tmp/log" || echo 0)"
again --data "$tmp/store"
check "an empty database when it is asked for" "$([ "$rc" = 0 ] && echo 1 || echo 0)"
rm -rf "$tmp/away"
installed; again --data "$tmp/elsewhere"
check "--data to a folder without the database: stops" "$([ "$rc" = 1 ] && [ ! -e "$tmp/elsewhere" ] && has "PIXELHOP_DATA=$tmp/store" && is grep -q "database of this install is $tmp/store" "$tmp/log" || echo 0)"
mv "$tmp/store" "$tmp/elsewhere"; again --data "$tmp/elsewhere"
check "--data to where the files were moved: used from now on" "$([ "$rc" = 0 ] && has "PIXELHOP_DATA=$tmp/elsewhere" && echo 1 || echo 0)"; rm -rf "$tmp/elsewhere"
installed; again --run docker
check "from start.sh to docker: the same database and port" "$([ "$rc" = 0 ] && has PIXELHOP_ADDR=:8080 && has PIXELHOP_DATA=/data && grep -q "$tmp/store:/data" "$tmp/app/compose.local.yml" && is grep -q '127.0.0.1:'"$app"':8080' "$tmp/app/compose.local.yml" || echo 0)"
again --run foreground
check "and back" "$([ "$rc" = 0 ] && has PIXELHOP_ADDR=127.0.0.1:$app && has "PIXELHOP_DATA=$tmp/store" && [ ! -e "$tmp/app/compose.local.yml" ] && echo 1 || echo 0)"
installed; printf 'services:\n    volumes:\n      - "files:/data"\n' >"$tmp/app/compose.local.yml"; sed -i.bak 's#^PIXELHOP_DATA=.*#PIXELHOP_DATA=/data#' "$tmp/app/.env"; again
check "a docker volume of your own: stops instead of starting an empty one" "$([ "$rc" = 1 ] && [ ! -e "$tmp/app/data" ] && [ ! -e "$tmp/app/files" ] && echo 1 || echo 0)"

for o in --port --hub-url; do
  installed; again "$o"
  check "$o without a value: says so and stops" "$([ "$rc" = 2 ] && is grep -q -- "$o needs a value" "$tmp/log" || echo 0)"
done

# printed commands, for a folder with a space in its name: a shell must read them as they are meant
installed; mv "$tmp/app" "$tmp/my pictures"; mv "$tmp/hub" "$tmp/my hub"; inst="$tmp/my pictures"
sed "s#^HOP_HUB_DIR=.*#HOP_HUB_DIR=\"$tmp/my hub\"#" "$inst/.env" >"$tmp/env"; cp "$tmp/env" "$inst/.env"
spaced() { rc=0; (cd "$inst" && PATH="$tmp/bin:$PATH" PHP_BIN=php HOME="$tmp" bash ./install.sh --yes --no-star "$@" </dev/null) >"$tmp/log" 2>&1 || rc=$?; }
line() { sed -n "s/^.*$1 *//p" "$tmp/log" | head -1; }   # what follows these words
enters() { [ "$(cd / && bash -c "${1%%&&*} && pwd" 2>/dev/null)" = "$2" ]; }
words() { bash -c "set -- ${1%% &&*}; echo \"\$#:\$1\"" 2>/dev/null; }
for run in foreground none; do
  spaced --run $run
  check "--run $run: the line that starts it enters a folder with a space" "$(enters "$(line 'Start it:')" "$inst" && echo 1 || echo 0)"
done
l="$(line 'every app:')"
check "the line that starts the hub names the file" "$([ "$(words "${l%%    *}")" = "1:$tmp/my hub/start-all.sh" ] && echo 1 || echo 0)"
spaced --run systemd
check "--run systemd: the line that copies the service names the file" "$([ "$(words "$(line 'sudo cp')")" = "2:$inst/deploy/generated/pixelhop.service" ] && echo 1 || echo 0)"
check "the service starts the program in that folder" "$(is grep -qxF "ExecStart=\"$inst/bin/pixelhop\"" "$inst/deploy/generated/pixelhop.service")"
if command -v systemd-analyze >/dev/null 2>&1; then
  systemd-analyze verify "$inst/deploy/generated/pixelhop.service" >"$tmp/verify" 2>&1 || true; cat "$tmp/verify" >>"$tmp/log"
  check "systemd reads the service without a complaint" "$(grep -q 'pixelhop.service' "$tmp/verify" && echo 0 || echo 1)"
fi
spaced --run foreground --dry-run
check "a dry run prints the hub's folder in quotes" "$(enters "$(line '(dry run) cd' | sed 's/^/cd /')" "$tmp/my hub" && echo 1 || echo 0)"
rm -rf "$inst" "$tmp/my hub"

# the self-test counts only an answer of the program that was just built
installed; printf '#!/bin/sh\nexit 1\n' >"$tmp/app/bin/pixelhop"; again
check "another program answers and the new one ends at once: not installed" "$([ "$rc" != 0 ] && ! grep -q 'started and answered' "$tmp/log" && echo 1 || echo 0)"
if command -v python3 >/dev/null 2>&1; then
  installed; : >"$tmp/listens"
  python3 -c 'import socket,time; s=socket.socket(); s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1); s.bind(("127.0.0.1",'"$app"')); s.listen(9); print(1,flush=True); time.sleep(60)' >"$tmp/listens" & old=$!
  for i in 1 2 3 4 5 6 7 8 9 10; do [ ! -s "$tmp/listens" ] || break; sleep 1; done
  again; kill $old 2>/dev/null || true; wait $old 2>/dev/null || true
  check "while the old program holds the port, the new one is tested on another" "$([ "$rc" = 0 ] && grep -q '/healthz' "$tmp/asked" && ! grep -q ':'"$app"'/healthz' "$tmp/asked" && echo 1 || echo 0)"
  check "it says that the old one goes on, and .env keeps the port" "$(grep -q 'old program' "$tmp/log" && has PIXELHOP_ADDR=0.0.0.0:$app && echo 1 || echo 0)"
fi

# a program that goes on writing after the line was found is not an error
installed; printf '#!/bin/sh\ncase "$*" in *list*) echo "hop:app-add x"; i=0; while [ $i -lt 20000 ]; do echo "hop:command-$i with a sentence about it" || exit 1; i=$((i+1)); done;; *) echo %s;; esac\n' "$secret" >"$tmp/bin/php"; again
check "a hub with a long list of commands is not called too old" "$([ "$rc" = 0 ] && ! grep -q 'too old' "$tmp/log" && echo 1 || echo 0)"
for f in install.sh update.sh uninstall.sh; do
  sed -n '/^rand_hex()/p' "$root/$f" >"$tmp/log"
  check "$f makes a secret without openssl" "$(bash -c 'set -eu -o pipefail; . "$1"; have() { false; }; x="$(rand_hex 20)"; [ ${#x} = 40 ] && case "$x" in *[!0-9a-f]*) exit 1;; esac' _ "$tmp/log" && echo 1 || echo 0)"
done
exit "$bad"
