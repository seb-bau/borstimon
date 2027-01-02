set -eu

cd "$(dirname "$0")/.."
if [ "$(id -u)" -ne 0 ]; then
    exec sudo sh deploy/install.sh "$@"
fi
if [ "$#" -gt 1 ] || { [ "$#" -eq 1 ] && [ "$1" != "--no-packages" ]; }; then
    echo "Aufruf: sh deploy/install.sh [--no-packages]" >&2
    exit 2
fi
if [ "$#" -eq 0 ]; then
    apt-get update
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-upgrade --no-install-recommends golang-go git postgresql postgresql-client iputils-ping iproute2 curl ca-certificates util-linux
fi
for tool in systemctl pg_dump pg_restore git go curl flock ping; do
    command -v "$tool" >/dev/null || { echo "Erforderliches Programm fehlt: $tool" >&2; exit 1; }
done
install -d -m 0755 /usr/local/sbin
exec bash deploy/borstimonctl install "$PWD"
