set -eu

cd "$(dirname "$0")/.."
test "$(id -u)" -eq 0 || { echo "Bitte mit sudo ausführen." >&2; exit 1; }
test -x ./borstimon || { echo "Zuerst go build -o borstimon . ausführen." >&2; exit 1; }
test -x /usr/bin/ping || { echo "Bitte iputils-ping installieren." >&2; exit 1; }

if ! getent passwd borstimon >/dev/null; then
    useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin borstimon
fi
test "$(id -gn borstimon)" = borstimon
test "$(id -u borstimon)" -ne 0
command -v pg_dump >/dev/null && command -v pg_restore >/dev/null || { echo "Bitte postgresql-client installieren." >&2; exit 1; }
install -d -m 0700 -o borstimon -g borstimon /var/backups/borstimon
systemctl start postgresql
sql() {
    runuser -u postgres -- psql -X -v ON_ERROR_STOP=1 -At -d postgres -c "$1"
}
role=$(sql "SELECT rolcanlogin AND NOT rolsuper AND NOT rolcreatedb AND NOT rolcreaterole FROM pg_roles WHERE rolname='borstimon'")
if [ -z "$role" ]; then
    runuser -u postgres -- createuser --no-createdb --no-createrole --no-superuser borstimon
elif [ "$role" != t ]; then
    echo "Vorhandene PostgreSQL-Rolle passt nicht zum Dienst." >&2
    exit 1
fi
owner=$(sql "SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname='borstimon'")
if [ -z "$owner" ]; then
    runuser -u postgres -- createdb --owner=borstimon borstimon
elif [ "$owner" != borstimon ]; then
    echo "Die Datenbank borstimon gehört bereits einer anderen Rolle." >&2
    exit 1
fi
runuser -u borstimon -- psql -X -w -d borstimon -c 'SELECT 1' >/dev/null
install -d -m 0755 /usr/local/bin /usr/share/borstimon
install -m 0755 ./borstimon /usr/local/bin/borstimon.new
mv -f /usr/local/bin/borstimon.new /usr/local/bin/borstimon
install -m 0644 prototype/live.html prototype/live.js prototype/history.js prototype/dashboard.js prototype/system.js prototype/system.css prototype/discovery.js prototype/monitor.css prototype/accounts.js prototype/snmp.js prototype/ssh.js prototype/https.js prototype/alerts.js prototype/style.css prototype/borstimon.webp /usr/share/borstimon/
install -m 0644 deploy/borstimon.service /etc/systemd/system/
capability=/etc/systemd/system/borstimon.service.d/20-borstimon-ping.conf
if diagnostic=$(LC_ALL=C runuser -u borstimon -- setpriv --no-new-privs /usr/bin/ping -n -q -c 1 -W 1 -- 127.0.0.1 2>&1); then
    rm -f "$capability"
else
    case "$diagnostic" in
        *"Operation not permitted"*|*"Permission denied"*) ;;
        *) echo "Lokaler Ping-Test fehlgeschlagen. $diagnostic" >&2; exit 1 ;;
    esac
    echo "Das Dienstkonto benötigt CAP_NET_RAW für Ping. Aktiviere die Berechtigung nur für BorstiMon."
    install -d -m 0755 /etc/systemd/system/borstimon.service.d
    install -m 0644 deploy/20-borstimon-ping.conf "$capability"
fi
systemctl daemon-reload
systemctl enable borstimon
systemctl restart borstimon
for attempt in $(seq 1 15); do
    if curl --silent --fail http://127.0.0.1:8787/api/health >/dev/null && systemctl is-active --quiet borstimon; then
        echo "BorstiMon läuft auf http://127.0.0.1:8787"
        echo "Administrator anlegen oder Passwort zurücksetzen mit sudo -u borstimon /usr/local/bin/borstimon admin NAME"
        exit 0
    fi
    sleep 1
done
journalctl -u borstimon -n 20 --no-pager
exit 1
