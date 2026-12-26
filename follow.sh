#!/usr/bin/env bash
# Keeps a Baton server on the newest build of main that passed every test. Copy it into
# a folder of its own on the server, and run it every minute as the user who deployed:
#
#   * * * * * ~/baton-auto/follow.sh ~/baton-server
#
# The server looks for builds itself, so nobody else needs a way in. It makes a backup
# before each update. When a build does not start, the one before comes back, and that
# build is not tried again. To try it again all the same, remove the file "failed".
set -euo pipefail
server=${1:-$HOME/baton-server}
builds=${2:-https://github.com/reny1cao/baton/releases/download/tested}
cd "$(dirname "$0")"

exec 9>lock
flock -n 9 || exit 0 # the last one is still at work

say() { echo "$(date -u +%FT%TZ) $*" >>log; }
get() { curl -fsSL --connect-timeout 10 --max-time 120 -o "$2" "$builds/$1" 2>/dev/null; }
compose() { (cd "$server" && docker compose "$@" </dev/null); }

if [ -e busy ]; then
  say "The last update was cut off. Starting the server again."
  compose up -d >>log 2>&1
  rm busy
fi

get SHA256SUMS list || exit 0 # there is no build, or GitHub does not answer: the next minute will do
sort list >wanted
sort "$server/app/SHA256SUMS" | cmp -s - wanted && exit 0
if [ -e failed ] && cmp -s wanted failed; then exit 0; fi

case $(uname -m) in
  x86_64) program=baton-linux-amd64 ;;
  *) program=baton-linux-arm64 ;;
esac
rm -rf next && mkdir next
while read -r _ name; do
  get "$name" "next/$name" || exit 0
done <wanted
cp wanted failed # until it runs, so that nothing goes round in circles
if ! (cd next && sha256sum -c ../wanted) >>log 2>&1; then
  say "The files of the new build are damaged. Nothing was changed."
  exit 1
fi
chmod 755 "next/$program"

backup() {
  rm -rf backups/partial && mkdir -p backups/partial &&
    compose cp -a stalwart:/etc/stalwart - | gzip >backups/partial/stalwart-config.tgz &&
    compose cp -a stalwart:/var/lib/stalwart - | gzip >backups/partial/stalwart-data.tgz &&
    tar -czf backups/partial/server.tgz -C "$server" --exclude ./app . &&
    mv backups/partial "backups/$(date -u +%Y%m%dT%H%M%SZ)" || return
  # The last twenty stay.
  ls -r backups | tail -n +21 | while read -r old; do rm -rf "backups/$old"; done
}

say "Updating to $(grep " \**$program\$" wanted | cut -c1-12)"
touch busy
rm -rf previous && cp -R "$server/app" previous
chmod 755 "previous/$program"
# Stopped, so that the mail files are complete and agree with each other.
if ! compose stop -t 30 >>log 2>&1 || ! (umask 077 && backup) 2>>log; then
  compose start >>log 2>&1
  rm busy
  say "The backup did not work, so the server stays as it was."
  exit 1
fi
if "next/$program" deploy --dir "$server" </dev/null >>log 2>&1; then
  rm busy failed
  say "Done."
  exit 0
fi
say "The new build did not start. The one before comes back."
"previous/$program" deploy --dir "$server" </dev/null >>log 2>&1 && say "It runs again." || say "That one did not start either."
rm busy
exit 1
