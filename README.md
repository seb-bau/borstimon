<img src="prototype/borstimon.webp" width="124" alt="Borsti mit Headset und Messkurve in der Brille">

# BorstiMon

BorstiMon überwacht Geräte per Ping und SNMPv2c. Wähle am Gerät einzelne Schnittstellen oder numerische Messwerte aus. Die deutsche Oberfläche erstellt für jeden Sensor einen Graphen und speichert die Historie in PostgreSQL.

## Auf Ubuntu Server 24.04 oder 26.04 LTS installieren

Der Build benötigt Go ab 1.24. Auf Ubuntu 26.04 reicht das reguläre Go-Paket. Bei einem älteren Go ab 1.21 lädt `GOTOOLCHAIN=auto` die benötigte Toolchain über den Go-Modulproxy nach. Auf dem Zielgerät genügt ein vorhandener SNMPv2c-Dienst mit Lesezugriff.

Die folgenden Befehle setzen eine lokale PostgreSQL-Standardinstallation mit Peer-Anmeldung und ein ausgechecktes Repository voraus. Führe sie im Projektverzeichnis aus. Für den Build muss der Go-Modulproxy erreichbar sein.

```bash
sudo apt update
sudo apt install golang-go postgresql iputils-ping curl
GOTOOLCHAIN=auto go build -o borstimon .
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
3. Wähle **Speichern und Sensor hinzufügen** und dann **Ping · ICMP → Ping hinzufügen**.
4. Die erste Messung wird sofort eingeplant. Die Anzeige aktualisiert sich alle vier Sekunden. Über **Jetzt prüfen** kannst du eine weitere Messung anfordern.

Der Sensor sendet pro Messung drei Pakete über das lokale Programm `ping`. Du kannst ein Intervall von 30, 60 oder 300 Sekunden wählen. Eine fehlende Antwort auf alle drei Pakete ergibt 100 % Verlust und keine Latenz. Lokale Fehler wie fehlende ICMP-Rechte erhalten einen eigenen Fehlertext ohne erfundene Messwerte.

PostgreSQL hält die Rohdaten sieben Tage vor. Für die Graphen bildet die API Mittelwerte über 5 Sekunden, 5 Minuten oder 30 Minuten, je nach gewähltem Zeitraum. Pausieren erhält die Historie. Löschen entfernt die zugehörigen Messwerte.

## Schnittstellen überwachen

1. Lege den Switch, Router oder Server über **Gerät hinzufügen** an.
2. Wähle **Sensor hinzufügen → SNMPv2c · Schnittstellen und Traffic**. Beim ersten Mal fragt BorstiMon nach der Lese-Community und dem UDP-Port (standardmäßig 161). **Prüfen und speichern** testet den Zugang.
3. Filtere die erkannten Schnittstellen nach Portname oder Beschreibung. Wähle einzelne Ports oder **Aktive auswählen**. Bereits angelegte Sensoren sind markiert.
4. Übernimm das Intervall und bestätige die Auswahl. Pro Port wird ein Sensor angelegt. Klicke auf eine Sensorzeile, um die Kurven für Empfang und Versand zu öffnen.

Im Graphen kannst du zwischen Traffic, prozentualer Auslastung, Fehlern und verworfenen Paketen pro Sekunde wechseln. Fehlende Zähler erscheinen als Strich. Die Geschwindigkeit für die Auslastung stammt aus der Schnittstellenerkennung beim Anlegen.

BorstiMon liest IF-MIB und IF-MIB-Erweiterungen aus. Es erkennt bis zu 2.048 Schnittstellen je Gerät und übernimmt bis zu 256 pro Auswahl. Namenswechsel am selben Index führen zu einer Fehlermeldung. Prüfe in diesem Fall die Zuordnung vor einer Neuanlage.

Die erste Abfrage liefert den Zählerstand. Die zweite folgt nach etwa drei Sekunden. Erst dann lässt sich die Datenrate aus der Differenz und der verstrichenen Zeit berechnen. Danach gilt das gewählte Intervall. Neustarts, Zählerrücksetzungen und unbekannte Werte können Lücken erzeugen. Das verhindert irreführende Spitzen. BorstiMon bevorzugt 64-Bit-Zähler. Bei 32-Bit-Zählern muss die Geschwindigkeit bekannt und das Zeitfenster kurz genug sein, um Mehrfachüberläufe auszuschließen.

## SNMP-Browser

Öffne **SNMP-Browser** am Gerät. Der Browser startet beim Systemzweig `1.3.6.1.2.1.1`. Du kannst einen Teilbaum seitenweise mit je 64 Einträgen laden, die geladenen Werte filtern oder eine einzelne numerische OID abfragen. Die Oberfläche kennt gängige System- und Schnittstellennamen. Herstellerspezifische OIDs lassen sich über ihre Nummer verwenden. Mit **＋ Sensor** legst du für einen numerischen Eintrag einen Rohwert-Sensor an. Für Bandbreite nutze den Traffic-Sensor, der die Zählerdifferenz berechnet.

## Zugang und Sicherung

SNMPv2c überträgt die Community unverschlüsselt. Verwende für jedes Gerät einen Lesezugang im geschützten Verwaltungsnetz und beschränke ihn am Ziel auf die IP-Adresse von BorstiMon und die benötigten OIDs. BorstiMon verwendet nur Leseoperationen. Alle lokalen Benutzer mit API-Zugriff können freigegebene OIDs abfragen.

Bei systemd liegt der Schlüssel für die verschlüsselten Communities unter `/var/lib/borstimon/snmp.key`. Sichere ihn getrennt von der Datenbank. Beim Wiederherstellen müssen diese Datei und die Datenbank zusammenpassen. Ohne den Schlüssel musst du die Communities erneut eingeben. Im Entwicklungsbetrieb verwendet BorstiMon `.borstimon/snmp.key` im Arbeitsverzeichnis, sofern `STATE_DIRECTORY` nicht gesetzt ist.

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

Die lokale Datei [prototype/index.html](prototype/index.html) enthält weiterhin den Entwurf mit simulierten Geräten und Sensoren. SSH, HTTPS und Skripte sind weiterhin Vorschauen. Der laufende Dienst bietet Ping, SNMP-Traffic und numerische OID-Sensoren an und liefert keine Demo-Daten aus.

## Lizenz

[GNU Affero General Public License, Version 3](LICENSE)
