set -eu

api=http://127.0.0.1:8787/api/devices
id=$(curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json '{"name":"SNMP","group":"Test","address":"127.0.0.1"}' "$api" | jq -r .id)
device="$api/$id"
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS -X PUT --json '{"port":1161,"community":"borstimon-ci"}' "$device/snmp"
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$device/snmp/browse?root=1.3.6.1.2.1.1" | jq -e 'any(.rows[]; .Name == "sysUpTime" and .Numeric)'
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$device/snmp/browse?root=1.3.6.1.2.1.1.3.0&exact=1" | jq -e '.rows[0].Type == "TimeTicks"'
targets=$(curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$device/snmp/ports" | jq -ce '[.[] | select(.Name=="lo") | .Index] | select(length == 1)')
request=$(jq -nc --argjson targets "$targets" '{kind:"traffic",targets:$targets,interval:30}')
sensor=$(curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json "$request" "$device/sensors" | jq -r '.[0]')
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json '{"kind":"oid","targets":["1.3.6.1.2.1.1.3.0"],"label":"Uptime","interval":30}' "$device/sensors"
for attempt in $(seq 1 16); do
  if curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$api" | jq -e --argjson id "$id" '
    .[] | select(.id==$id) | .sensors |
    any(.[]; .kind=="traffic" and .incoming!=null and .outgoing!=null) and
    any(.[]; .kind=="oid" and .incoming>0)' >/dev/null; then
    break
  fi
  sleep 1
done
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$api" | jq -e --argjson id "$id" '
  .[] | select(.id==$id) | (.sensors | length == 2) and
  (.sensors | any(.[]; .kind=="oid" and .incoming>0)) and (tostring | contains("borstimon-ci") | not)'
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$device/history?sensor=$sensor&hours=1" | jq -e 'any(.points[]; .incoming!=null and .outgoing!=null and .inErrors!=null and .outErrors!=null and .inDiscards!=null and .outDiscards!=null)'
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS -X PUT --json '{"paused":true,"interval":60}' "$device/sensors/$sensor"
sudo systemctl restart borstimon
curl -b "$RUNNER_TEMP/borstimon.cookies" --retry 5 --retry-connrefused -fsS "$device/snmp/ports" | jq -e 'any(.[]; .Name=="lo")'
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$api" | jq -e --argjson id "$id" '.[] | select(.id==$id) | any(.sensors[]; .kind=="traffic" and .paused)'
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json '{}' -X DELETE "$api/$id"
sh tests/resources.sh
