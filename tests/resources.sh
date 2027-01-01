set -eu

api=http://127.0.0.1:8787/api/devices
access='{"port":1161,"community":"borstimon-ci"}'
create_device() {
  curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json "{\"name\":\"$1\",\"group\":\"Systeme\",\"address\":\"127.0.0.1\"}" "$api"
}
delete_entry() {
  curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json '{}' -X DELETE "$1"
}

first=$(create_device Eins | jq -er '.id')
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS -X PUT --json "$access" "$api/$first/snmp"
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS -X PUT --json "$access" "$api/$first/group-snmp"
id=$(create_device Zwei | jq -er 'select(.port==1161) | .id')
device="$api/$id"
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$api" | jq -e --argjson first "$first" --argjson id "$id" '
  any(.[]; .id==$first and .ownAccess and .groupPort==1161) and
  any(.[]; .id==$id and (.ownAccess|not) and .port==1161) and
  (tostring | contains("borstimon-ci") | not)'
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$device/snmp/ports" | jq -e 'any(.[]; .Name=="lo")'

template=$(curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json '{"name":"Traffic","sensors":[{"kind":"traffic","target":"lo","interval":60}]}' http://127.0.0.1:8787/api/templates | jq -er .id)
payload=$(jq -nc --argjson template "$template" '{template:$template,revision:1,address:"127.0.0.1",group:"Systeme"}')
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json "$payload" "$device/template" | jq -e '.added==1 and .issues==[]'
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json "$payload" "$device/template" | jq -e '.existing==1 and .added==0'
traffic=$(curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$api" | jq -er --argjson id "$id" '.[] | select(.id==$id) | .sensors[] | select(.kind=="traffic" and .label=="lo") | .id')
delete_entry "$device/sensors/$traffic"

for kind in ram disk uptime cpu; do
  echo "Teste $kind"
  url="$device/snmp/resources?kind=$kind"
  if [ "$kind" = cpu ]; then
    for attempt in $(seq 1 30); do
      status=$(curl -b "$RUNNER_TEMP/borstimon.cookies" -sS -o /dev/null -w '%{http_code}' "$url")
      if [ "$status" != 422 ]; then
        break
      fi
      sleep 3
    done
  fi
  target=$(curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$url" | jq -er '.[0].Target')
  body=$(jq -nc --arg kind "$kind" --arg target "$target" '{kind:$kind,targets:[$target],interval:30}')
  sensor=$(curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json "$body" "$device/sensors" | jq -er '.[0]')
done
for attempt in $(seq 1 15); do
  if curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$api" | jq -e --argjson id "$id" '
    .[] | select(.id==$id) | .sensors | all(.[]; .incoming!=null)' >/dev/null; then
    break
  fi
  sleep 1
done
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$api" | jq -e --argjson id "$id" '
  .[] | select(.id==$id) | .sensors | length==4 and
  all(.[]; .incoming!=null and .incoming>=0 and .problem=="" and
    (if .kind=="uptime" then .incoming>0 else .incoming<=100 end) and
    (if .kind=="ram" or .kind=="disk" then .capacity>0 and .used>=0 and .used<=.capacity else true end))'
test "$(curl -b "$RUNNER_TEMP/borstimon.cookies" -sS -o /dev/null -w '%{http_code}' --json '{}' -X DELETE "$api/$first/group-snmp")" = 409
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS -X PUT --json "$access" "$device/snmp"
delete_entry "$api/$first/group-snmp"
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$api" | jq -e --argjson id "$id" 'any(.[]; .id==$id and .ownAccess and .groupPort==null)'
test "$(curl -b "$RUNNER_TEMP/borstimon.cookies" -sS -o /dev/null -w '%{http_code}' --json '{}' -X DELETE "$device/snmp")" = 409
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS -X PUT --json "$access" "$api/$first/group-snmp"
delete_entry "$device/snmp"
delete_entry "$api/$first"
sudo systemctl restart borstimon
curl -b "$RUNNER_TEMP/borstimon.cookies" --retry 5 --retry-connrefused -fsS "$device/snmp/resources?kind=uptime" | jq -e 'length==1'
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$api" | jq -e --argjson id "$id" 'any(.[]; .id==$id and (.ownAccess|not) and .port==1161 and (.sensors|length)==4)'
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$device/history?sensor=$sensor&hours=1" | jq -e 'any(.points[]; .incoming!=null)'
delete_entry "$device"
last=$(create_device Drei | jq -er 'select(.port==null) | .id')
delete_entry "$api/$last"
