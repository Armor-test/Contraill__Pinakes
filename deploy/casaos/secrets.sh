#!/bin/sh
# Merge KEY=VALUE lines from stdin (e.g. the Google OAuth client) into the
# root-only secrets file, keeping keys not on stdin, and make sure both
# MongoDB passwords exist (generated once, alphanumeric so they need no
# escaping):
#   MONGO_INITDB_ROOT_PASSWORD  root user "pinakes" (health check, admin tasks)
#   PINAKES_MONGO_PASSWORD      app user "pinakes_app" (readWrite on pinakes only)
# Older installs used one password for both; the root one is kept and the app
# gets a new one. Usage (as root): secrets.sh /DATA/AppData/pinakes/secrets.env
set -eu
f=${1:?usage: secrets.sh <secrets file>}
umask 077
mkdir -p "$(dirname "$f")"
tmp=$(mktemp)
[ -f "$f" ] && cp "$f" "$tmp"
get() { grep "^$1=" "$tmp" | tail -n 1 | cut -d= -f2- || true; }
set_key() { # set_key KEY VALUE: replace or append
  grep -v "^$1=" "$tmp" > "$tmp.n" || true
  mv "$tmp.n" "$tmp"
  printf '%s=%s\n' "$1" "$2" >> "$tmp"
}
random() { head -c 64 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 32; }
while IFS= read -r line || [ -n "$line" ]; do
  case "$line" in '' | \#*) continue ;; esac
  set_key "${line%%=*}" "${line#*=}"
done
root=$(get MONGO_INITDB_ROOT_PASSWORD)
app=$(get PINAKES_MONGO_PASSWORD)
[ -n "$root" ] || root=${app:-$(random)}
{ [ -n "$app" ] && [ "$app" != "$root" ]; } || app=$(random)
set_key MONGO_INITDB_ROOT_PASSWORD "$root"
set_key PINAKES_MONGO_PASSWORD "$app"
install -m 0600 "$tmp" "$f"
rm -f "$tmp"
