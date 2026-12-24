#!/bin/bash
# Builds the service on this computer and installs it on the server.
#   deploy/deploy.sh root@host            build, check, install; rolls back by itself if it fails
#   deploy/deploy.sh root@host rollback   return the state before the last deploy
# Broker, translate key and ADMIN_ROLES are taken from backend/.env.
set -euo pipefail
cd "$(dirname "$0")/.."
host=${1:?usage: deploy/deploy.sh root@host [rollback]}

if [ "${2:-}" = rollback ]; then
  exec ssh "$host" 'bash -s rollback' < deploy/remote.sh
fi

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT

(
  set -a; . backend/.env; set +a
  umask 077
  echo "PORT=2200" > "$stage/.env"
  for name in MQTT_URL MQTT_USER MQTT_PASSWORD GOOGLE_TRANSLATE_API_KEY ADMIN_ROLES; do
    value=${!name:-}
    [ -n "$value" ] || [ $name = ADMIN_ROLES ] || { echo "$name is not set in backend/.env"; exit 1; }
    case $value in *\'*) echo "$name must not contain a single quote"; exit 1;; esac
    printf "%s='%s'\n" $name "$value" >> "$stage/.env"
  done
  [ -n "${ADMIN_ROLES:-}" ] || echo "WARNING: ADMIN_ROLES is empty, everyone who is signed in is an operator"
)

(cd backend && go test ./... && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o "$stage/qst" .)
[ -d node_modules ] || npm ci
npm run build
cp -R dist "$stage/dist"
cp deploy/qst.server.service deploy/remote.sh "$stage/"
find "$stage/dist" -name .DS_Store -delete
chmod -R u=rwX,go=rX "$stage/dist"

COPYFILE_DISABLE=1 tar czf - --uid 0 --gid 0 -C "$stage" . |
  ssh "$host" 'set -e; new=/opt/qst-admin.new; rm -rf $new; mkdir -m 700 $new; tar xzpf - -C $new; bash $new/remote.sh install'
