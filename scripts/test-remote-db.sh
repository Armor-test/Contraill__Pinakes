#!/bin/sh
# Run Go tests on this machine against a throwaway MongoDB replica set on
# another host (no local Docker/Mongo needed). The DB is reached over an SSH
# tunnel and the container is removed afterwards, leaving the host clean.
# Usage: scripts/test-remote-db.sh <ssh-host> [go test flags]
set -eu
host=${1:?usage: $0 <ssh-host> [go test flags]}
shift
port=27018
name=pinakes-testdb
sock=$(mktemp -u)

cleanup() {
  ssh -S "$sock" -O exit "$host" 2>/dev/null || true
  ssh "$host" "docker rm -f -v $name >/dev/null 2>&1" || true
}
trap cleanup EXIT

ssh "$host" "docker rm -f -v $name >/dev/null 2>&1
  docker run -d --rm --name $name -p 127.0.0.1:$port:27017 --ulimit nofile=64000:64000 mongo:8.0 \
    --replSet rs0 --wiredTigerCacheSizeGB 0.25 >/dev/null &&
  until docker exec $name mongosh --quiet --eval 'if (!db.hello().isWritablePrimary) { try { rs.initiate() } catch (e) {} quit(1) }' >/dev/null 2>&1; do sleep 1; done"

ssh -M -S "$sock" -fN -o ExitOnForwardFailure=yes -L "$port:127.0.0.1:$port" "$host"

cd "$(dirname "$0")/../backend"
PINAKES_TEST_MONGO_URI="mongodb://127.0.0.1:$port/?directConnection=true" PINAKES_REQUIRE_MONGO=1 \
  go test -race -count=1 "$@" ./...
