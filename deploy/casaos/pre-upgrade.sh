#!/bin/sh
# Run (as root) before `make deploy` replaces a running installation:
#   1. keeps the running image as pinakes:previous, for `make rollback`;
#   2. dumps the pinakes database to /DATA/AppData/pinakes/backups (root-only),
#      keeping the last 3 dumps. The dump runs inside the MongoDB container
#      with its own credentials, so no password appears on this host's
#      command line. A first install (nothing running yet) is skipped.
# SKIP_DUMP=1 keeps step 1 only (e.g. an installation that holds no data yet).
# Usage: pre-upgrade.sh
set -eu
dir=/DATA/AppData/pinakes/backups
if ! docker inspect pinakes-mongo >/dev/null 2>&1 || [ "$(docker inspect -f '{{.State.Running}}' pinakes-mongo)" != true ]; then
  echo "pre-upgrade: no running installation, nothing to back up"
  exit 0
fi
image=ghcr.io/contraill/pinakes:latest
if docker image inspect "$image" >/dev/null 2>&1; then
  docker tag "$image" pinakes:previous
fi
if [ "${SKIP_DUMP:-}" = 1 ]; then
  echo "pre-upgrade: database dump skipped (SKIP_DUMP=1)"
  exit 0
fi
umask 077
mkdir -p "$dir"
out="$dir/pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ).archive.gz"
docker exec pinakes-mongo sh -c 'mongodump --quiet --archive --gzip --db pinakes \
  -u "$MONGO_INITDB_ROOT_USERNAME" -p "$(cat "$MONGO_INITDB_ROOT_PASSWORD_FILE")" --authenticationDatabase admin' > "$out.tmp"
mv "$out.tmp" "$out"
ls -1t "$dir"/pre-upgrade-*.archive.gz | tail -n +4 | xargs -r rm -f
echo "pre-upgrade: database saved to $out"
