#!/bin/sh
# Writes the Google OAuth client from KEY=VALUE lines on stdin
# (PINAKES_GOOGLE_CLIENT_ID, PINAKES_GOOGLE_CLIENT_SECRET) into the secrets
# directory as files the app reads (*_FILE), owned by the app user, mode 0400.
# Other lines are ignored; no input changes nothing.
# Usage (as root): google-client.sh /DATA/AppData/pinakes/secrets
set -eu
dir=${1:?usage: google-client.sh <secrets directory>}
install -d -m 0755 "$dir"
while IFS= read -r line || [ -n "$line" ]; do
  key=${line%%=*} val=${line#*=}
  case "$key" in
    PINAKES_GOOGLE_CLIENT_ID) f=google_client_id ;;
    PINAKES_GOOGLE_CLIENT_SECRET) f=google_client_secret ;;
    *) continue ;;
  esac
  umask 077
  printf '%s\n' "$val" > "$dir/$f.new"
  chown 65532:65532 "$dir/$f.new"
  chmod 0400 "$dir/$f.new"
  mv "$dir/$f.new" "$dir/$f"
done
