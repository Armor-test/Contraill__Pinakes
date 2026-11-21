#!/bin/bash
# Entrypoint of pinakes-mongo (mongo:8.0 plus these scripts).
# Auth on a single-member replica set needs a keyFile; members never change,
# so a fresh one is generated at every start and never stored.
set -euo pipefail
# The previous start's keyfile survives a restart and belongs to mongodb; with
# fs.protected_regular (Debian's default) even root may not reopen it for
# writing in the sticky /tmp, so remove it first.
rm -f /tmp/keyfile
head -c 756 /dev/urandom | base64 > /tmp/keyfile
chmod 400 /tmp/keyfile
chown 999:999 /tmp/keyfile
exec docker-entrypoint.sh "$@"
