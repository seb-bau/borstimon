<img src="prototype/borstimon.webp" width="124" alt="Borsti mit Headset und Messkurve in der Brille">

# BorstiMon

BorstiMon überwacht Geräte per ICMP von einem Ubuntu-Server aus. Pro Gerät lässt sich ein Ping-Sensor anlegen. Die deutsche Oberfläche zeigt Minimum, Mittelwert, Maximum und Paketverlust der letzten Messung sowie den Verlauf der Antwortzeit oder des Paketverlusts.

## Auf Ubuntu Server 24.04 LTS installieren

Die folgenden Befehle setzen eine lokale PostgreSQL-Standardinstallation mit Peer-Anmeldung und ein ausgechecktes Repository voraus. Führe sie im Projektverzeichnis aus. Für den Build muss der Go-Modulproxy erreichbar sein.

```bash
sudo apt update
sudo apt install golang-go postgresql iputils-ping curl
go build -o borstimon .
sudo sh deploy/install.sh
```

Der Installer legt bei Bedarf den Systembenutzer, die PostgreSQL-Rolle und die Datenbank `borstimon` an. Verwende diese Namen ausschließlich für BorstiMon. Das Skript installiert die Binärdatei unter `/usr/local/bin`, die Oberfläche unter `/usr/share/borstimon` und die Unit unter `/etc/systemd/system`. Es aktiviert den Autostart und prüft die lokale API. Die Anwendung legt ihre Tabellen beim ersten Start an. Für Updates den Build und die Installation erneut ausführen.

**Zugriff**  
BorstiMon hat noch keine Benutzeranmeldung. Die Anwendung lauscht ausschließlich auf [127.0.0.1:8787](http://127.0.0.1:8787). Alle lokalen Benutzer mit Zugriff auf diesen Port können Geräte und Messwerte verwalten. Für einen entfernten Server nutze auf dem Arbeitsplatz einen SSH-Tunnel und ersetze `benutzer@server` durch deinen SSH-Zugang.

```bash
ssh -N -L 8787:127.0.0.1:8787 benutzer@server
```

## Erste Messung

1. Öffne [BorstiMon](http://127.0.0.1:8787) und wähle **Gerät hinzufügen**.
2. Trage als Namen „Monitoring-Server“ und als Adresse `127.0.0.1` ein.
3. Wähle **Speichern und Sensor hinzufügen** und dann **Ping hinzufügen**.
4. Die erste Messung wird sofort eingeplant. Die Anzeige aktualisiert sich alle vier Sekunden. Über **Jetzt prüfen** kannst du eine weitere Messung anfordern.

Der Sensor sendet pro Messung drei Pakete über das lokale Programm `ping`. Du kannst ein Intervall von 30, 60 oder 300 Sekunden wählen. Eine fehlende Antwort auf alle drei Pakete ergibt 100 % Verlust und keine Latenz. Lokale Fehler wie fehlende ICMP-Rechte erhalten einen eigenen Fehlertext ohne erfundene Messwerte.

PostgreSQL hält die Rohdaten sieben Tage vor. Für die Graphen bildet die API Mittelwerte über 5 Sekunden, 5 Minuten oder 30 Minuten, je nach gewähltem Zeitraum. Pausieren erhält die Historie. Löschen entfernt die zugehörigen Messwerte.

## Betrieb und Diagnose

```bash
systemctl status borstimon
sudo journalctl -u borstimon -n 50 --no-pager
sudo -u borstimon psql -d borstimon -c 'SELECT 1'
systemctl show borstimon -p User -p AmbientCapabilities -p CapabilityBoundingSet
```

Die Installation testet den lokalen Ping unter dem Dienstkonto mit gesperrter Rechteerweiterung. Wenn das Konto keine ICMP-Sockets öffnen darf, erhält der Dienst über die von BorstiMon verwaltete Datei `/etc/systemd/system/borstimon.service.d/20-borstimon-ping.conf` die zusätzliche Berechtigung `CAP_NET_RAW`. Sie gilt dann auch für den Go-Prozess. Die systemweite Ping-Konfiguration bleibt unverändert. Bei erneuter Installation und erfolgreichem Test ohne Zusatzrechte entfernt der Installer diese Datei wieder.

Bei fehlender ICMP-Berechtigung die Gruppen des Dienstkontos mit `id borstimon` und den zugelassenen Bereich mit `sysctl net.ipv4.ping_group_range` prüfen. Der Dienst arbeitet ohne Root-Rechte. Die Überwachung benötigt keinen zusätzlichen Agenten auf dem Ziel.

## Entwicklung

Für den lokalen Start aus dem Repository mit einer eigenen PostgreSQL-Datenbank ab Version 14 unterstützt `BORSTIMON_DSN` das Schlüssel-Wert-Format von lib/pq. `BORSTIMON_WEB` legt bei Bedarf das Verzeichnis der Webdateien fest.

```bash
BORSTIMON_DSN="host=/var/run/postgresql dbname=borstimon_dev" go run .
```

### Tests

```bash
go vet ./...
go test -race ./...
BORSTIMON_TEST_PING=1 BORSTIMON_TEST_DSN="host=/var/run/postgresql dbname=borstimon_test" go test -race -v ./...
```

Der letzte Aufruf benötigt eine eigene Testdatenbank mit Rechten zum Erstellen eines Schemas sowie ICMP-Zugriff auf die Loopback-Adresse. Der Test legt ein temporäres Schema an und löscht es zum Abschluss. Die beiden Integrationstests lassen sich auch einzeln aktivieren.

### Separate Oberflächendemo

Die lokale Datei [prototype/index.html](prototype/index.html) enthält weiterhin den Entwurf mit simulierten Geräten und Sensoren. SNMPv2c, SSH, HTTPS und Skripte sind dort Vorschauen. Der laufende Dienst bietet ausschließlich den echten Ping-Sensor an und liefert keine Demo-Daten aus.

## Lizenz

[GNU Affero General Public License, Version 3](LICENSE)
