# BorstiMon

BorstiMon soll die Überwachung von Linux-Servern und Netzwerkgeräten vereinfachen. Du legst ein Gerät an, wählst Sensoren aus und siehst die zugehörigen Graphen direkt am Gerät.

## Oberfläche ausprobieren

Öffne [prototype/index.html](prototype/index.html) aus einer lokalen Kopie dieses Repositorys in einem aktuellen Browser. Die Dateien in `prototype` müssen zusammenbleiben. Es sind weder eine Installation noch ein Webserver erforderlich.

1. Wähle **Gerät hinzufügen** und gib einen Namen, eine Beispieladresse wie `192.0.2.42` und eine Gruppe ein.
2. Klicke auf **Speichern und Sensor hinzufügen**.
3. Wähle unter **SNMPv2c** den Eintrag **Datenverkehr** und markiere zwei Ports.
4. Übernimm die Auswahl. Der erste Graph zeigt den ein- und ausgehenden Verkehr. Ein Klick auf eine andere Sensorzeile wechselt den Graphen.

Unter **Webserver 01** findest du außerdem eine Beispielwarnung für das Dateisystem `/var`. Über **SSH → Systemdienst** kannst du mehrere Dienste auswählen.

**Stand des Prototyps**  
Alle Messwerte, Schnittstellen und Dienste sind simuliert. Die Demo stellt keine Netzwerkverbindungen zu Zielgeräten her, führt keine Skripte aus und speichert keine Eingaben dauerhaft. Ein Neuladen stellt die Ausgangsdaten wieder her. Verwende nur Beispieldaten.

## Geplanter Betrieb

- Native Installation auf Ubuntu Server als systemd-Dienst ohne Docker
- Ein zentraler Server für bis zu 1.000 Sensoren als Auslegungsziel
- SNMPv2c als Schwerpunkt, dazu Ping, SSH, HTTPS-Zertifikate und Inhaltsprüfungen
- Keine eigene Software auf Zielgeräten. Für SNMP und SSH muss der jeweilige Dienst bereitstehen.
- Eigene Skripte als Erweiterung auf dem Monitoring-Server

Die Monitoring-Engine, die Datenbank und das Ubuntu-Paket sind noch nicht implementiert.

## Tests

Die Tests für die simulierten Messwerte laufen mit Node.js 22 oder neuer ohne zusätzliche Pakete über `node --test tests/model.test.cjs`. Für die Demo selbst ist Node.js nicht erforderlich.

## Lizenz

[GNU Affero General Public License, Version 3](LICENSE)
