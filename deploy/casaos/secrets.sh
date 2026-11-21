#!/bin/sh
# Maintains the two root-only (0600) secret files of a CasaOS install:
#   mongo.env    MONGO_INITDB_ROOT_PASSWORD  root user "pinakes" (health check, admin tasks)
#                PINAKES_MONGO_PASSWORD      app user "pinakes_app" (readWrite on pinakes only)
#   secrets.env  PINAKES_MONGO_PASSWORD and whatever KEY=VALUE lines arrive on
#                stdin (the Google OAuth client); read by the app container,
#                which never sees the root password.
# Passwords are generated once (alphanumeric, so they need no escaping). Older
# installs kept the root password in secrets.env; it is moved to mongo.env.
# Usage (as root): secrets.sh /DATA/AppData/pinakes
set -eu
dir=${1:?usage: secrets.sh <app data directory>}
umask 077
mkdir -p "$dir"
app_f="$dir/secrets.env" mongo_f="$dir/mongo.env"
touch "$app_f" "$mongo_f"
get() { grep "^$2=" "$1" | tail -n 1 | cut -d= -f2- || true; }
set_key() { # set_key FILE KEY VALUE: replace or append
  grep -v "^$2=" "$1" > "$1.n" || true
  printf '%s=%s\n' "$2" "$3" >> "$1.n"
  mv "$1.n" "$1"
}
del_key() { grep -v "^$2=" "$1" > "$1.n" || true; mv "$1.n" "$1"; }
random() { head -c 64 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 32; }

while IFS= read -r line || [ -n "$line" ]; do
  case "$line" in '' | \#*) continue ;; esac
  set_key "$app_f" "${line%%=*}" "${line#*=}"
done
root=$(get "$mongo_f" MONGO_INITDB_ROOT_PASSWORD)
[ -n "$root" ] || root=$(get "$app_f" MONGO_INITDB_ROOT_PASSWORD)
[ -n "$root" ] || root=$(random)
app=$(get "$mongo_f" PINAKES_MONGO_PASSWORD)
[ -n "$app" ] || app=$(get "$app_f" PINAKES_MONGO_PASSWORD)
{ [ -n "$app" ] && [ "$app" != "$root" ]; } || app=$(random)
set_key "$mongo_f" MONGO_INITDB_ROOT_PASSWORD "$root"
set_key "$mongo_f" PINAKES_MONGO_PASSWORD "$app"
set_key "$app_f" PINAKES_MONGO_PASSWORD "$app"
del_key "$app_f" MONGO_INITDB_ROOT_PASSWORD
chmod 600 "$app_f" "$mongo_f"
