#!/bin/bash
# Health check of pinakes-mongo: initiates the single-node replica set on first
# boot, creates the app user "pinakes_app" (readWrite on the pinakes database
# only) and reports healthy once this node is a writable primary. Passwords
# come from the environment or, Docker-secrets style, from *_FILE paths.
set -euo pipefail
root=${MONGO_INITDB_ROOT_PASSWORD:-$(cat "${MONGO_INITDB_ROOT_PASSWORD_FILE:?}")}
PINAKES_MONGO_PASSWORD=${PINAKES_MONGO_PASSWORD:-$(cat "${PINAKES_MONGO_PASSWORD_FILE:?}")}
export PINAKES_MONGO_PASSWORD
exec mongosh --quiet -u "$MONGO_INITDB_ROOT_USERNAME" -p "$root" --authenticationDatabase admin --eval "
  if (!db.hello().isWritablePrimary) {
    try { rs.initiate({_id: 'rs0', members: [{_id: 0, host: 'mongo:27017'}]}) } catch (e) {}
    quit(1)
  }
  const a = db.getSiblingDB('admin');
  if (!a.getUser('pinakes_app')) {
    a.createUser({user: 'pinakes_app', pwd: process.env.PINAKES_MONGO_PASSWORD, roles: [{role: 'readWrite', db: 'pinakes'}]})
  }"
