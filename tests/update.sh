set -eu

cache=/var/cache/borstimon-build
source_dir=$cache/testsource
state=/var/lib/borstimon-updates
ctl=/usr/local/sbin/borstimonctl
api=http://127.0.0.1:8787/api
builder() {
    sudo -u borstimon-build env HOME="$cache" "$@"
}
commit() {
    builder git -C "$source_dir" -c user.name=Test -c user.email=test@example.org commit -qam "$1"
}
query() {
    sudo -u borstimon psql -X -v ON_ERROR_STOP=1 -At -d borstimon -c "$1"
}

sentinel=$(mktemp -d)
sudo env work="$sentinel" build_dir="$sentinel" "$ctl" status
test -d "$sentinel"
rmdir "$sentinel"

sudo systemd-analyze verify /etc/systemd/system/borstimon-update.service /etc/systemd/system/borstimon-update.timer
if systemctl is-enabled --quiet borstimon-update.timer; then exit 1; fi
sudo "$ctl" auto on
systemctl is-active --quiet borstimon-update.timer
sudo "$ctl" auto off

builder mkdir "$source_dir"
tar -cf - .git | builder tar -xf - -C "$source_dir"
builder git -C "$source_dir" checkout -q -f -B main HEAD
builder git init -q --bare "$cache/upstream.git"
builder git --git-dir="$cache/upstream.git" config "url.file://$source_dir.insteadOf" https://github.com/seb-bau/borstimon.git
first=$(git rev-parse HEAD)
test "$(sudo cat "$state/current")" = "$first"
before=$(sha256sum /usr/local/bin/borstimon /usr/share/borstimon/live.html)
key=$(sudo sha256sum /var/lib/borstimon/snmp.key)
sudo "$ctl" check

builder sh -c 'echo >> "$1/prototype/live.html"' sh "$source_dir"
commit Update
second=$(builder git -C "$source_dir" rev-parse HEAD)
sudo "$ctl" update
test "$(sudo cat "$state/current")" = "$second"
test "$before" != "$(sha256sum /usr/local/bin/borstimon /usr/share/borstimon/live.html)"
saved=$(sudo cat "$state/previous")
sudo "$ctl" scheduled
test "$(sudo cat "$state/previous")" = "$saved"
test "$(query "SELECT count(*) FROM devices WHERE name='Lokal'")" = 1

query "INSERT INTO devices(name,address,group_name) VALUES('Nach Update','localhost','Test')"
builder sed -i '/monitor := newMonitor/i\    db.Exec("DELETE FROM devices")\n    return fmt.Errorf("Simulierter Startfehler")' "$source_dir/main.go"
commit Startfehler
if sudo "$ctl" scheduled; then exit 1; fi
test "$(sudo cat "$state/current")" = "$second"
test "$(query "SELECT count(*) FROM devices WHERE name='Nach Update'")" = 1
test "$(sudo cat "$state/previous")" = "$saved"
curl -fsS "$api/health"
sudo "$ctl" scheduled

dump=/var/backups/borstimon-updates/$saved/database.dump
sudo cp "$dump" "$dump.original"
sudo truncate -s 0 "$dump"
if sudo "$ctl" rollback --confirm; then exit 1; fi
sudo mv "$dump.original" "$dump"
test "$(sudo cat "$state/current")" = "$second"
curl -fsS "$api/health"

sudo "$ctl" rollback --confirm
test "$(query "SELECT count(*) FROM devices WHERE name='Nach Update'")" = 0
test "$(query "SELECT count(*) FROM devices WHERE name='Lokal'")" = 1
test "$before" = "$(sha256sum /usr/local/bin/borstimon /usr/share/borstimon/live.html)"
test "$key" = "$(sudo sha256sum /var/lib/borstimon/snmp.key)"
test "$(sudo cat "$state/current")" = "$first"
test "$(query 'SELECT count(*) FROM sessions')" = 0
sudo "$ctl" scheduled
curl -fsS "$api/health"
sudo "$ctl" status
