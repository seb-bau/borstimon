set -eu

dir=$(mktemp -d "$RUNNER_TEMP/ssh.XXXXXXXX")
unit=borstimon-ci-test.service
cleanup() {
  sudo systemctl stop "$unit" || true
  sudo rm -f "/run/systemd/system/$unit"
  sudo systemctl daemon-reload
  if [ -f "$dir/pid" ]; then kill "$(cat "$dir/pid")" || true; fi
  rm -rf "$dir"
}
trap cleanup EXIT
ssh-keygen -q -t ed25519 -N '' -f "$dir/host"
ssh-keygen -q -t ed25519 -N 'test-only' -f "$dir/user"
cat > "$dir/config" <<EOF
ListenAddress 127.0.0.1
Port 22882
HostKey $dir/host
AuthorizedKeysFile $dir/user.pub
PidFile $dir/pid
PasswordAuthentication no
KbdInteractiveAuthentication no
DisableForwarding yes
AllowUsers $(id -un)
EOF
/usr/sbin/sshd -f "$dir/config" -E "$dir/log"
printf '[Service]\nExecStart=/usr/bin/sleep infinity\n' | sudo tee "/run/systemd/system/$unit" >/dev/null
sudo systemctl daemon-reload
sudo systemctl start "$unit"

api=http://127.0.0.1:8787/api/devices
first=$(curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json '{"name":"Linux A","address":"127.0.0.1","group":"Linux"}' "$api" | jq -er .id)
fingerprint=$(ssh-keygen -lf "$dir/host.pub" | cut -d' ' -f2)
probe=$(curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json '{"port":22882}' "$api/$first/ssh/host" | jq -er .fingerprint)
test "$probe" = "$fingerprint"

credentials() {
  jq -nc --arg user "$(id -un)" --rawfile key "$dir/user" --arg fingerprint "$fingerprint" \
    '{port:22882,user:$user,privateKey:$key,passphrase:"test-only",fingerprint:$fingerprint}'
}
credentials | curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS -X PUT --json @- "$api/$first/group-ssh"
id=$(curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json '{"name":"Linux B","address":"127.0.0.1","group":"Linux"}' "$api" | jq -er 'select(.sshPort==22882) | .id')
device="$api/$id"
test "$(curl -b "$RUNNER_TEMP/borstimon.cookies" -sS -o /dev/null -w '%{http_code}' "$device/ssh/resources?kind=ssh_ram")" = 422
test "$(curl -b "$RUNNER_TEMP/borstimon.cookies" -sS -o /dev/null -w '%{http_code}' -X PUT --json '{"port":22882,"fingerprint":"falsch"}' "$device/ssh/host")" = 422
jq -nc --arg fingerprint "$fingerprint" '{port:22882,fingerprint:$fingerprint}' |
  curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS -X PUT --json @- "$device/ssh/host"

for kind in ssh_cpu ssh_ram ssh_disk ssh_service; do
  echo "Teste $kind"
  target=$(curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$device/ssh/resources?kind=$kind" | jq -er --arg kind "$kind" --arg unit "$unit" '
    if $kind=="ssh_service" then .[] | select(.Target==$unit and .State=="Aktiv") | .Target else .[0].Target end')
  sensor=$(jq -nc --arg kind "$kind" --arg target "$target" '{kind:$kind,targets:[$target],interval:60}' |
    curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json @- "$device/sensors" | jq -er '.[0]')
done
wait_for_samples() {
  for attempt in $(seq 1 24); do
    if curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$api" | jq -e --argjson id "$id" --argjson expected "$1" '
      .[] | select(.id==$id) | .sensors | length==4 and
      all(.[]; .incoming!=null and .incoming>=0 and .incoming<=100 and .problem=="" and
        (if .kind=="ssh_service" then .incoming==$expected
         elif .kind=="ssh_cpu" then true else .capacity>0 and .used>=0 and .used<=.capacity end))' >/dev/null; then
      return 0
    fi
    sleep 1
  done
  curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$api" | jq --argjson id "$id" '.[] | select(.id==$id) | .sensors'
  return 1
}
wait_for_samples 100
test "$(curl -b "$RUNNER_TEMP/borstimon.cookies" -sS -o /dev/null -w '%{http_code}' -X DELETE --json '{}' "$api/$first/group-ssh")" = 409
sudo systemctl stop "$unit"
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS -X PUT --json '{"now":true}' "$device/sensors/$sensor"
wait_for_samples 0
credentials | curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS -X PUT --json @- "$device/ssh"
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$api" | jq -e --argjson id "$id" 'any(.[]; .id==$id and .sshOwn) and (tostring|test("PRIVATE KEY|test-only")|not)'
jq -nc --arg fingerprint "$fingerprint" '{port:22882,fingerprint:$fingerprint,inherit:true}' |
  curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS -X PUT --json @- "$device/ssh/host"
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json '{}' -X DELETE "$api/$first"
sudo systemctl restart borstimon
curl -b "$RUNNER_TEMP/borstimon.cookies" --retry 5 --retry-connrefused -fsS "$device/history?sensor=$sensor&hours=1" | jq -e 'any(.points[]; .incoming!=null)'
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$api" | jq -e --argjson id "$id" 'any(.[]; .id==$id and (.sshOwn|not) and .sshPort==22882)'
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS "$device/ssh/resources?kind=ssh_ram" | jq -e '.[0].Capacity>0'
curl -b "$RUNNER_TEMP/borstimon.cookies" -fsS --json '{}' -X DELETE "$device"
