#!/bin/sh
# One-time migration for installs created before MongoDB authentication: the
# running, unauthenticated pinakes-mongo gets its root user before it is
# recreated with --keyFile (auth). Fresh installs are handled by the image's
# MONGO_INITDB_* variables. Safe to run on every deploy.
# Usage (as root): enable-mongo-auth.sh /DATA/AppData/pinakes/secrets.env
set -eu
secrets=${1:?usage: enable-mongo-auth.sh <secrets file>}
docker inspect pinakes-mongo >/dev/null 2>&1 || exit 0
pw=$(grep '^MONGO_INITDB_ROOT_PASSWORD=' "$secrets" | tail -n 1 | cut -d= -f2-)
if docker exec pinakes-mongo mongosh --quiet -u pinakes -p "$pw" --authenticationDatabase admin \
  --eval 'db.runCommand({ping: 1}).ok' >/dev/null 2>&1; then
  exit 0 # the user already exists
fi
docker exec pinakes-mongo mongosh --quiet \
  --eval "db.getSiblingDB('admin').createUser({user: 'pinakes', pwd: '$pw', roles: ['root']})" >/dev/null
echo "created MongoDB user 'pinakes' on the existing database"
