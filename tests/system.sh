set -eu

api=http://127.0.0.1:8787/api/system
cookies="$RUNNER_TEMP/borstimon.cookies"
curl -fsS http://127.0.0.1:8787/system.js >/dev/null
curl -b "$cookies" -fsS "$api" | jq -e '.stats.dbSize>0 and .backup.configured and .history[0].total>0'
curl -b "$cookies" -fsS -X PUT --json '{"enabled":false,"time":"03:00"}' "$api/plan"
curl -b "$cookies" -fsS --json '{}' "$api/backup"
for attempt in $(seq 1 30); do
  if curl -b "$cookies" -fsS "$api" | jq -e '.backup.running==false' >/dev/null; then
    break
  fi
  sleep 1
done
id=$(curl -b "$cookies" -fsS "$api" | jq -er 'select(.backup.problem=="" and .backup.running==false) | .backup.items[] | select(.complete and (.automatic|not)) | .id')
sudo -u borstimon /usr/local/bin/borstimon verify "$id"
sudo -u postgres createdb -O borstimon borstimon_restore_test
sudo -u borstimon /usr/local/bin/borstimon restore "$id" borstimon_restore_test /var/lib/borstimon/restore-test
sudo -u borstimon cmp /var/lib/borstimon/snmp.key /var/lib/borstimon/restore-test/snmp.key
sudo -u borstimon psql -X -At -d borstimon_restore_test -v ON_ERROR_STOP=1 -c "SELECT EXISTS(SELECT FROM devices WHERE name='Lokal') AND EXISTS(SELECT FROM ping_samples) AND NOT EXISTS(SELECT FROM sessions)" | grep -qx t
curl -b "$cookies" -fsS "$api" | jq -e '.backup.plan.enabled==false'
