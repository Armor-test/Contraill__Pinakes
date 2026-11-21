#!/bin/bash
# Health check for pinakes-mongo: initiates the single-node replica set on first
# boot, creates the app user "pinakes_app" (readWrite on the pinakes database
# only) and reports healthy once this node is a writable primary.
exec mongosh --quiet -u "$MONGO_INITDB_ROOT_USERNAME" -p "$MONGO_INITDB_ROOT_PASSWORD" --authenticationDatabase admin --eval "
  if (!db.hello().isWritablePrimary) {
    try { rs.initiate({_id: 'rs0', members: [{_id: 0, host: 'mongo:27017'}]}) } catch (e) {}
    quit(1)
  }
  const a = db.getSiblingDB('admin');
  if (!a.getUser('pinakes_app')) {
    a.createUser({user: 'pinakes_app', pwd: process.env.PINAKES_MONGO_PASSWORD, roles: [{role: 'readWrite', db: 'pinakes'}]})
  }"
