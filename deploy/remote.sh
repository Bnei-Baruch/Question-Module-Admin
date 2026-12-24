#!/bin/bash
# Runs on the server, started by deploy.sh.
set -euo pipefail
app=/opt/qst-admin
new=/opt/qst-admin.new
unit=qst.server.service
unit_file=/etc/systemd/system/$unit
backups=/root/qst-backups

rollback() {
  local last
  last=$(ls -d "$backups"/*/ 2>/dev/null | tail -1)
  [ -n "$last" ] || { echo "no backup in $backups"; return 1; }
  echo "restoring $last"
  systemctl stop $unit || true
  tar xzpf "$last/app.tar.gz" -C "$(dirname $app)"
  cp "$last/$unit" "$unit_file"
  systemctl daemon-reload
  systemctl start $unit
  sleep 3
  systemctl is-active $unit
}

healthy() { # port
  for _ in $(seq 20); do
    curl -fsS -m 3 "http://127.0.0.1:$1/health_check" 2>/dev/null | grep -q '"status":"ok"' && return 0
    sleep 1
  done
  return 1
}

[ "$(id -u)" = 0 ] || { echo "root is required"; exit 1; }
if [ "${1:-}" = rollback ]; then rollback; exit; fi

[ -n "$(systemctl show -p FragmentPath --value $unit)" ] || { echo "$unit is not installed on $(hostname), wrong server?"; exit 1; }
if [ -n "$(systemctl show -p DropInPaths --value $unit)" ]; then
  echo "$unit has drop-in files, they may override the new unit:"
  systemctl show -p DropInPaths --value $unit
  exit 1
fi

echo "== trying the new service on port 2299, the old one keeps working"
(
  set -a; . $new/.env; set +a
  PORT=2299 MQTT_CLIENT_ID=qst-check STATIC_DIR=$new/dist exec $new/qst
) > $new/check.log 2>&1 &
check=$!
trap 'kill $check 2>/dev/null || true; rm -rf $new' EXIT
if ! healthy 2299; then
  cat $new/check.log
  echo "the new service does not start, nothing was changed"
  exit 1
fi
kill $check; wait $check 2>/dev/null || true

echo "== backup"
umask 077
backup=$backups/$(date +%Y%m%d-%H%M%S)
mkdir -p "$backup"
cp "$(systemctl show -p FragmentPath --value $unit)" "$backup/$unit"
tar czf "$backup/app.tar.gz" --exclude=log.txt --exclude=error.log -C "$(dirname $app)" "$(basename $app)"
echo "$backup"

echo "== install"
restore() { trap - ERR; echo "FAILED, rolling back"; rollback; exit 1; }
trap restore ERR
systemctl stop $unit
mv -f $new/qst $new/.env $app/
rm -rf $app/dist
mv $new/dist $app/dist
install -m 644 $new/$unit $unit_file
systemctl daemon-reload
systemctl enable $unit 2>/dev/null
systemctl start $unit
if ! healthy 2200; then
  journalctl -u $unit -n 30 --no-pager
  restore
fi
curl -fsS -o /dev/null http://127.0.0.1:2200/orginaizer
echo "== deployed"
