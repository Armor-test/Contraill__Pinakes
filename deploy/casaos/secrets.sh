#!/bin/sh
# Merge KEY=VALUE lines from stdin (e.g. the Google OAuth client) into the
# root-only secrets file, keeping keys not on stdin, and make sure a MongoDB
# password exists (generated once, alphanumeric so it needs no escaping).
# Usage (as root): secrets.sh /DATA/AppData/pinakes/secrets.env < oauth.env
set -eu
f=${1:?usage: secrets.sh <secrets file>}
umask 077
mkdir -p "$(dirname "$f")"
tmp=$(mktemp)
[ -f "$f" ] && cp "$f" "$tmp"
set_key() { # set_key KEY VALUE: replace or append
  grep -v "^$1=" "$tmp" > "$tmp.n" || true
  mv "$tmp.n" "$tmp"
  printf '%s=%s\n' "$1" "$2" >> "$tmp"
}
while IFS= read -r line || [ -n "$line" ]; do
  case "$line" in '' | \#*) continue ;; esac
  set_key "${line%%=*}" "${line#*=}"
done
if ! grep -q '^PINAKES_MONGO_PASSWORD=' "$tmp"; then
  set_key PINAKES_MONGO_PASSWORD "$(head -c 64 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 32)"
fi
set_key MONGO_INITDB_ROOT_PASSWORD "$(grep '^PINAKES_MONGO_PASSWORD=' "$tmp" | tail -n 1 | cut -d= -f2-)"
install -m 0600 "$tmp" "$f"
rm -f "$tmp"
