<img src="prototype/borstimon.webp" width="124" alt="Borsti mit Headset und Messkurve in der Brille">

# BorstiMon

BorstiMon überwacht Geräte per Ping, SNMPv2c, SNMPv3, SSH, HTTPS, TCP und DNS. Wähle am Gerät Zertifikate, Webseiten, systemd-Dienste, CPU, RAM, Festplatten, Betriebszeit, Schnittstellen oder einzelne numerische Messwerte aus. Die deutsche Oberfläche erstellt für jeden Sensor einen Graphen und speichert die Historie in PostgreSQL.

## Auf Ubuntu Server 24.04 oder 26.04 LTS installieren

Für eine neue Installation auf Ubuntu Server mit systemd und lokaler PostgreSQL-Standardinstallation benötigst du ein Konto mit sudo-Rechten. Wenn Git schon installiert ist, reichen die letzten drei Befehle.

```bash
sudo apt-get update
sudo apt-get install -y git ca-certificates
git clone https://github.com/seb-bau/borstimon.git
cd borstimon
sh deploy/install.sh
```

Der Installer richtet die Ubuntu-Pakete, das Dienstkonto `borstimon`, die gleichnamige Datenbank und PostgreSQL-Rolle mit Peer-Anmeldung sowie das separate Baukonto `borstimon-build` ein. Verwende diese Namen ausschließlich für BorstiMon. Beim ersten Start prüft er den lokalen Ping, die API und die Oberfläche. Im Terminal kannst du anschließend den ersten Administrator anlegen. Mit Enter überspringst du diesen Schritt. Es gibt kein Standardpasswort.

Das Programm liegt unter `/usr/local/bin/borstimon`, die Webdateien unter `/usr/share/borstimon` und die systemd-Units unter `/etc/systemd/system`. Go ab 1.21 lädt die im Projekt benötigte Toolchain über `GOTOOLCHAIN=auto` nach. Dafür und für die Module braucht das Baukonto Netzwerkzugriff. Wenn die Pakete bereits installiert sind, überspringt `sh deploy/install.sh --no-packages` die Paketverwaltung.

**Bestehende Installation** Aktualisiere einmalig den vertrauenswürdigen Checkout auf den gewünschten Stand und führe darin `sh deploy/install.sh` aus. Das richtet auch `borstimonctl` und den optionalen Timer ein. Eine vollständige Standardinstallation wird vor dem Programmwechsel gesichert. Eigene systemd-Erweiterungen bleiben erhalten. Installationen mit eigener Datenbankverbindung, externen Umgebungsdateien oder abweichendem Dienstkonto brauchen eine individuell geplante Aktualisierung. Der Assistent bricht bei erkannten Abweichungen ab.

**Zugriff**
Falls du das Administratorkonto übersprungen hast, kannst du es nachträglich anlegen. Wähle einen eigenen Namen und ein Passwort mit mindestens 12 Zeichen.

```sh
sudo -u borstimon /usr/local/bin/borstimon admin meinname
```

Der Befehl setzt bei einem bestehenden Konto das Passwort zurück, macht es zum Administrator und beendet seine Sitzungen. Bei weiteren Updates bleiben alle Konten erhalten. Es gibt kein Standardpasswort. Ohne Anmeldung sind nur die Anmeldeseite mit ihren statischen Dateien, die Sitzungsfunktionen und `GET /api/health` erreichbar.

Unten im Seitenmenü unter **Profil → Benutzer verwalten** können Administratoren Konten anlegen, Rollen ändern, Passwörter zurücksetzen und andere Konten löschen. Lesekonten sehen alle Geräte, Sensoren, deren Konfiguration im Inventar und die Graphen. Aktive Abfragen, Alarmverwaltung und Änderungen an Geräten erfordern Administratorrechte. Jedes Konto kann sein eigenes Passwort ändern. Änderungen an einem Konto beenden dessen Sitzungen. Eine Sitzung gilt maximal zwölf Stunden.

Die Anwendung lauscht ausschließlich auf [127.0.0.1:8787](http://127.0.0.1:8787). Für einen entfernten Server nutze auf dem Arbeitsplatz einen SSH-Tunnel und ersetze `benutzer@server` durch deinen SSH-Zugang.

```bash
ssh -N -L 8787:127.0.0.1:8787 benutzer@server
```

## Updates und Rollback

Die Versionsverwaltung liegt unter `/usr/local/sbin/borstimonctl`. Die Systemseite zeigt bei einem Git-Build die ersten zwölf Zeichen der installierten Commit-ID. Alle Wartungsbefehle laufen lokal mit sudo.

| Befehl | Wirkung |
| --- | --- |
| `sudo borstimonctl status` | Installierte Version, letzter Wiederherstellungspunkt und Status des Timers |
| `sudo borstimonctl check` | Stand des öffentlichen GitHub-Branches `main` abrufen und vergleichen |
| `sudo borstimonctl update` | Neuen Stand bauen, sichern, einspielen und prüfen |
| `sudo borstimonctl auto on` | Tägliche Aktualisierung aktivieren |
| `sudo borstimonctl auto off` | Tägliche Aktualisierung deaktivieren |
| `sudo borstimonctl rollback` | Nach Bestätigung zum letzten Wiederherstellungspunkt zurückkehren |
| `sudo borstimonctl recover` | Eine unterbrochene Wartung anhand der lokalen Zustandsdateien zurücksetzen |

Die Automatik ist bei der Installation aus. Nach Aktivierung startet der systemd-Timer täglich zwischen 04:00 und 04:15 Uhr Serverzeit. Ein ausgeschalteter Server holt diesen Termin nicht nach. Bei gestopptem Monitoring-Dienst überspringt die Automatik den Lauf. Protokoll und nächsten Termin findest du mit `sudo journalctl -u borstimon-update.service` und `systemctl list-timers borstimon-update.timer`.

**Quelle und Vertrauensgrenze** Der Updater verwendet `https://github.com/seb-bau/borstimon.git` und übernimmt neue Commits auf `main` einschließlich Änderungen zwischen veröffentlichten Versionen. Bei bekannter Commit-ID muss der aktuelle Stand in der Historie der neuen Version enthalten sein. Der Build erfolgt über das separate Baukonto. Der Dienst übernimmt das daraus erzeugte Programm und die in `deploy/web-files` aufgeführten Webdateien. Der Updater führt keine nachgeladenen Installationsskripte als Root aus. Änderungen am Wartungsprogramm, an Systempaketen oder an systemd-Units erfordern einen separat geprüften Installationsschritt. Aktiviere die Automatik nur, wenn du diesen Änderungen am Anwendungsprogramm vertraust.

### Ablauf und Sicherungen

1. BorstiMon sperrt parallele Wartungsläufe. Die Versionsprüfung und der Build laufen vor der Dienstpause. Ist der Stand bereits aktuell, endet die Prüfung ohne Neustart.
2. Der Dienst stoppt für eine konsistente Sicherung. Der Updater kopiert Programm, Webdateien und Schlüssel und exportiert die gesamte Datenbank ohne aktive Sitzungen. Er prüft die Prüfsummen, liest das PostgreSQL-Archiv vollständig und prüft den Platz für eine separate Wiederherstellungsdatenbank.
3. Erst danach wechselt er Programm und Webdateien. Beim Neustart übernimmt BorstiMon die Schemaänderungen. Die Startprüfung erwartet zweimal hintereinander einen aktiven Dienst, eine erfolgreiche Datenbankprüfung und die installierten Dateien für Anmeldung und Hauptskript.
4. Bei einer fehlgeschlagenen Startprüfung stellt der Updater das vorherige Paket mit seiner Datenbank und seinem Schlüssel wieder her. Eine zurückgesetzte Version wird bei geplanten Läufen übersprungen. Eine neuere Version oder ein bewusst gestartetes manuelles Update kann erneut eingespielt werden.

Plane das Wartungsfenster auch für den Datenbankexport ein. Dauer und Platzbedarf hängen vom Datenumfang ab. Die letzten drei vollständigen Wartungssicherungen liegen nach erfolgreicher Wartung unter `/var/backups/borstimon-updates/`, die passenden Schlüssel getrennt unter `/var/lib/borstimon-updates/keys/`. Diese lokalen Sicherungen sind nur für Root vorgesehen. Sie ergänzen die regulären Sicherungen unter **System**. Sichere beide Teile getrennt extern.

### Zurücksetzen

**Ein Rollback setzt auch Gerätekonfiguration, Konten und Messwerte auf den Sicherungszeitpunkt zurück.** Der manuelle Rollback sichert den aktuellen Stand zuvor erneut. Für einen bewusst unbeaufsichtigten Aufruf ist `sudo borstimonctl rollback --confirm` möglich. Bei der Wiederherstellung werden Sitzungen beendet, offene Alarmmails storniert und Messaufträge neu terminiert.

Der Updater stellt zuerst eine separate PostgreSQL-Datenbank wieder her und wechselt die Namen in einer Transaktion. Die verdrängte Datenbank bleibt unter `borstimon_alt_…` erhalten. Diese Datenbanken und eventuell nach einem Fehler verbliebene `borstimon_stage_…` belegen weiter Speicher. Prüfe sie nach erfolgreicher Wiederherstellung und entferne nur eindeutig entbehrliche Kopien. Andere offene Verbindungen zur Datenbank können den Namenstausch verhindern.

Bei einem Abbruch etwa durch Stromausfall zuerst `sudo borstimonctl status` und die Dienstprotokolle prüfen. Behebe die Ursache, etwa fehlenden Speicherplatz oder externe Datenbankverbindungen, und führe bei angezeigter unterbrochener Wartung `sudo borstimonctl recover` aus. Der Befehl nutzt den gespeicherten Stand vor dem Wechsel. Anschließend Anmeldung, aktuelle Messungen und Benachrichtigungen prüfen.

## Dashboard und Navigation

Nach der Anmeldung öffnet sich das **Dashboard**. Die Kacheln zählen Sensoren. Ein Klick zeigt die zugehörige Liste. Das Ringdiagramm rechts zählt Geräte nach ihrem jeweils wichtigsten Status. Bei einem Ausfall des übergeordneten Sensors erscheinen betroffene Geräte als abhängig. Pausierte Sensoren bleiben als pausiert erkennbar. Ausstehende und veraltete Messwerte werden getrennt angezeigt.

- **Aktive Alarme** zeigt bis zu vier laufende Alarme mit den noch nicht quittierten zuerst. Innerhalb beider Gruppen stehen kritische Alarme vor Warnungen. Über **Alle anzeigen** erreichst du die vollständige Liste. Eine Zeile öffnet direkt den Sensor. Ein Sensorfehler kann schon sichtbar sein, bevor die eingestellte Zahl aufeinanderfolgender Messungen einen Alarm auslöst.
- **Live-Verläufe** zeigt bis zu drei Sensoren der letzten Stunde. Markierte Sensoren haben Vorrang. Freie Plätze werden mit anderen Sensoren mit Messwert aufgefüllt. Für Traffic gibt es zwei Kurven. Lücken im Verlauf bleiben sichtbar.
- **Geräte**, **Sensoren** und **Favoriten** lassen sich durchsuchen und nach Status filtern. Der Stern speichert ein Gerät oder einen Sensor für dein Konto. Auch Lesekonten können eigene Favoriten verwalten und aktive Alarme ansehen. Für Alarmregeln, Protokoll, Kanäle, E-Mail und Wartungsfenster sind Administratorrechte erforderlich.
- **Gerätebaum** zeigt Untergruppen, wenn Gruppennamen Schrägstriche enthalten, etwa `Büro/Server/Linux`. Das dient der Navigation. Für Zugänge, Alarmregeln und Wartungsfenster zählt weiterhin der vollständige Gruppenname. Eine Regel für `Büro` wird also nicht automatisch auf `Büro/Server` angewendet. Über **…** an einer Gruppe mit eigenen Geräten verwaltest du diese Einstellungen.
- **Vollbild** blendet die Seitenleiste aus. Falls der Browser es erlaubt, öffnet sich die Ansicht im nativen Vollbild. Mit **Esc** oder der Schaltfläche oben rechts kehrst du zurück. Der Hell- oder Dunkelmodus folgt zunächst der Systemeinstellung. Eine manuelle Auswahl bleibt pro Konto im Browser gespeichert.

## Netzwerkkarten und LLDP

1. Öffne **Netzwerkkarten → Neue Karte**, gib einen Namen ein und markiere die Geräte. Mit dem Suchfeld kannst du nach Standort, Gruppe, Gerätename oder Adresse filtern. Ein Gerät kann auf mehreren Karten erscheinen.
2. Wähle **LLDP erkennen**. BorstiMon fragt die Geräte der Karte mit eigenem oder geerbtem SNMPv2c- oder SNMPv3-Zugang ab. LLDP muss am Gerät aktiviert und die LLDP-MIB für diesen Zugang lesbar sein. Ein Nachbar kann auch ohne eigenen SNMP-Zugang erkannt werden, wenn er auf der Karte steht.
3. Prüfe Geräte, Anschlüsse und Traffic-Sensoren in der Vorschau. Wähle die gewünschten Verbindungen und bestätige mit **Übernehmen**. Bei einer Karte ohne Verbindungen ist die automatische Anordnung vorausgewählt. **Verbinden** ergänzt manuell weitere Verbindungen.
4. Ziehe Geräte an die gewünschte Stelle. BorstiMon speichert die Position beim Loslassen. **Anordnen** berechnet die Positionen aller Geräte neu. Ziehe die freie Fläche zum Verschieben der Ansicht. Nutze das Mausrad oder **+** und **−** zum Zoomen, **Einpassen** für die gesamte Karte und die Vollbildtaste in der Kopfzeile für die Wandanzeige.

### Erkennung und Messwerte

Die Erkennung läuft auf Anforderung. Sie liest LLDP-Nachbartabellen, lokale Portangaben und Managementadressen aus. Sie prüft ausschließlich bereits eingerichtete Geräte der Karte und kontaktiert keine gemeldeten Fremdadressen. Die Zuordnung vergleicht Management-IP, Chassis-ID und Systemnamen mit den Geräten der Karte und ihren LLDP-Angaben. Fehlende, mehrdeutige oder widersprüchliche Treffer erscheinen als Hinweise. Meldungen beider Seiten mit identischen Anschlüssen werden zusammengefasst. Verschiedene Portpaare können parallel bestehen.

Wiederhole die Erkennung nach Umbauten. Sie ergänzt Verbindungen und löscht keine vorhandenen. Ein ausbleibender LLDP-Eintrag allein löst keinen Alarm aus. Pro Karte sind bis zu 1.000 Geräte und 4.096 Verbindungen möglich. Pro Gerät werden bis zu 2.048 Einträge je LLDP-Spalte verarbeitet. Mit **Anhalten** wartest du nur noch auf laufende Abfragen.

- Der Gerätestatus und die Messwerte aktualisieren sich mit der Live-Ansicht. Ein Klick auf das Gerät öffnet dessen Sensoren.
- Bei einer eindeutigen Übereinstimmung von Portname und Traffic-Sensor schlägt die Erkennung den Sensor vor. Ohne Zuordnung bleibt die Linie grau. Klicke auf die Verbindung oder öffne **Verbindungen** unter der Karte, um den Sensor eines der beiden Endpunkte zuzuordnen. Weitere Traffic-Sensoren legst du am Gerät unter **Sensor hinzufügen → Schnittstellen und Traffic** an.
- Die Linie zeigt den Zustand dieses Sensors. **Port inaktiv** kennzeichnet einen gemeldeten Portausfall. Die Auslastung bezieht sich auf den höheren der beiden aktuellen Datenströme im Verhältnis zur gespeicherten Portgeschwindigkeit. Fehlt die Geschwindigkeit, erscheint die Empfangsrate. Die Details zeigen beide Richtungen aus Sicht des zugeordneten Geräts und führen zum Graphen.

### Alarmabhängigkeiten und Rechte

Über **Verbindung → Alarmabhängigkeit** bestimmst du das übergeordnete Gerät und den Sensor, dessen Ausfall die Folgealarme des anderen Geräts unterdrückt. Die Zuordnung gilt nach ausdrücklicher Bestätigung für das Gerät auf allen Karten und ersetzt eine eventuell bestehende Abhängigkeit. Kreise werden abgewiesen. Zum Aufheben wähle unter **Gerät bearbeiten → Abhängig von** den Eintrag **Keinem Sensor**.

Lesekonten können Karten ansehen und navigieren. Änderungen, LLDP-Abfragen und Alarmabhängigkeiten sind Administratoren vorbehalten. **Bearbeiten** ändert Kartenname und Geräteauswahl oder löscht die Karte. Das Entfernen einer Verbindung oder Karte lässt Geräte, Sensoren, Messwerte und Alarmabhängigkeiten bestehen.

## Erste Messung

1. Öffne [BorstiMon](http://127.0.0.1:8787) und melde dich an. Wähle **Gerät hinzufügen**.
2. Trage als Namen „Monitoring-Server“ und als Adresse `127.0.0.1` ein.
3. Wähle **Speichern und Sensor hinzufügen** und dann **Ping · ICMP → Ping hinzufügen**.
4. Die erste Messung wird sofort eingeplant. Die Anzeige aktualisiert sich alle vier Sekunden. Über **Jetzt prüfen** kannst du eine weitere Messung anfordern.

Der Sensor sendet pro Messung drei Pakete über das lokale Programm `ping`. Du kannst ein Intervall von 30, 60 oder 300 Sekunden wählen. Eine fehlende Antwort auf alle drei Pakete ergibt 100 % Verlust und keine Latenz. Lokale Fehler wie fehlende ICMP-Rechte erhalten einen eigenen Fehlertext ohne erfundene Messwerte.

## Langzeitarchiv und Graphen

Öffne einen Sensor und wähle **1 Std.**, **24 Std.**, **7 Tage**, **30 Tage**, **1 Jahr** oder **5 Jahre**. Die Linie zeigt den Mittelwert je Zeitabschnitt. Die Schattierung zeigt die Spanne vom kleinsten bis zum größten Wert. Die Tabelle darunter fasst den gewählten Zeitraum zusammen. Bewege die Maus über den Graphen oder tippe auf einen Punkt, um das einzelne Intervall zu prüfen. Bei Tastaturbedienung wählst du den Graphen mit Tab und wechselst mit den Pfeiltasten zwischen Messpunkten. Mit **Esc** oder **Gesamtwerte** kehrst du zur Zusammenfassung zurück.

Die gespeicherte Auflösung richtet sich nach dem Alter der Messwerte.

| Alter | Gespeicherte Messwerte |
| --- | --- |
| Bis 7 Tage | Einzelmessungen im eingestellten Sensorintervall |
| Über 7 bis 30 Tage | 5-Minuten-Werte |
| Über 30 Tage bis 1 Jahr | Stundenwerte |
| Über 1 bis 5 Jahre | Tageswerte |
| Über 5 Jahre | Löschen nach Ablauf des vollständigen UTC-Tages |

Für die Ansichten bis einschließlich 7 Tage fasst BorstiMon die Einzelmessungen zur Anzeige wie bisher über 5 Sekunden, 5 Minuten oder 30 Minuten zusammen. Die Ansichten für 30 Tage, 1 Jahr und 5 Jahre verwenden durchgehend 5 Minuten, 1 Stunde und 1 Tag. Zeitabschnitte beginnen an festen UTC-Grenzen. Der erste angezeigte Langzeitabschnitt beginnt an der vorherigen Intervallgrenze. Jahreszeiträume berücksichtigen Schalttage.

BorstiMon verdichtet die numerischen Graphenwerte für Ping, SNMP, SSH, HTTPS, TCP und DNS getrennt nach Sensor und Kanal. Beim Ping kommen die Extremwerte aus den einzelnen Paketlaufzeiten. Der Mittelwert gewichtet jede erfolgreiche Ping-Messung gleich. Paketverlust wird unabhängig davon berechnet. Für Traffic bleiben Empfang, Versand, Fehler und verworfene Pakete getrennt. Nur vorhandene Werte zählen zum Durchschnitt. Eine fehlende Messung zählt also nicht als null. Textliche Fehlerdetails und Antwortinhalte gehören nicht zum Langzeitarchiv. Für das Alarmprotokoll gelten weiterhin 30 Tage.

### Betrieb und Updates

Beim Start legt der Dienst die Tabellen `ping_archive` und `snmp_archive` in PostgreSQL an. Es ist kein zusätzlicher Dienst erforderlich. Vorhandene Rohdaten fließen automatisch ins Archiv ein, sobald sie das entsprechende Alter erreichen. Bereits vor dem Update gelöschte Messwerte lassen sich nicht rekonstruieren.

Die Verdichtung läuft im Hintergrund beim Start und danach im Minutentakt. Bei Rückstand folgen kleinere Verarbeitungsschritte direkt aufeinander. Der Dienst verarbeitet nur abgeschlossene Zeitabschnitte und schreibt die Zusammenfassung in derselben Datenbanktransaktion, in der er die Ausgangsdaten entfernt. Bei Fehlern bleiben die Ausgangsdaten erhalten. Das Dienstprotokoll meldet Fehler unter `Archivierung`. Die Anzeige liest auch noch nicht verdichtete Werte. Speichere bei der Sicherung die gesamte PostgreSQL-Datenbank einschließlich der Archivtabellen.

Pausieren erhält die Historie innerhalb der Aufbewahrungsfristen. Beim Löschen eines Geräts oder Sensors werden auch dessen Archivwerte entfernt.

## Verfügbarkeit, SLA und Berichte

1. Öffne **Berichte**. Wähle alle Sensoren, eine genaue Gruppe, ein Gerät oder einen Sensor.
2. Wähle den Zeitraum und das Verfügbarkeitsziel. Der Standard ist 99,9 %. Eigene Zeiträume umfassen bis zu 366 Kalendertage. Das Enddatum zählt mit, der heutige Tag bis zum Abrufzeitpunkt. Für die Tagesgrenzen gilt Europe/Berlin einschließlich Sommerzeit.
3. Klicke auf **Auswerten**. Die Sensoren mit der geringsten Verfügbarkeit stehen zuerst. Klappe eine Zeile auf, um die längste und die letzte Ausfallzeit, die Anzahl der Ausfälle sowie das erlaubte Ausfallbudget zu sehen.
4. **PDF exportieren** erstellt eine mehrseitige A4-Übersicht. **CSV exportieren** enthält die Detailwerte in Sekunden, Zeitstempel mit Zeitzone und die Sensorquelle. Die CSV nutzt UTF-8, Semikolon und Dezimalkomma. Beide Exporte umfassen die gesamte Auswahl. Auch Lesekonten dürfen Berichte abrufen und exportieren.

### So berechnet BorstiMon das SLA

Die Verfügbarkeit ist der Anteil der verfügbaren Zeit an der gemessenen Zeit außerhalb der Wartung. Bei einem Ziel von 99,9 % sind in 30 vollständig überwachten Tagen 43 Minuten und 12 Sekunden Ausfall erlaubt. BorstiMon vergleicht die ungerundeten Zeiten pro Sensor. Die Übersicht gewichtet nach Messdauer und summiert die Ausfallzeiten aller Sensoren. Parallele Ausfälle mehrerer Sensoren zählen dabei einzeln.

- Als Ausfall gelten ein vom Sensor gemeldeter Fehler, 100 % Paketverlust, eine inaktive Schnittstelle oder ein inaktiver systemd-Dienst. Ein teilweise verlorener Ping und reine Schwellwertwarnungen zählen als verfügbar. Quittierungen und unterdrückte Benachrichtigungen ändern den Messwert nicht.
- Ein Messwert gilt ab der Messung bis zur nächsten Messung oder maximal ein Abfrageintervall. Bis zu zwei Sekunden Verzögerung werden beim Anschluss der nächsten Messung toleriert. Aufeinanderfolgende Ausfallmessungen bilden einen Ausfall. Zeiträume werden an den Berichtsgrenzen abgeschnitten.
- Wartung, Pausen, Zeiten außerhalb eines Sensorzeitplans und fehlende Messungen gehen nicht in das SLA ein. Die **Messabdeckung** zeigt, wie viel der Kalenderzeit abzüglich gemessener Wartung tatsächlich überwacht wurde. Ein kurzer beobachteter Zeitraum kann das Ziel erreichen und dennoch eine geringe Abdeckung haben. Ohne verwertbare Messung erscheint **Keine Daten**.
- Die Erfassung beginnt beim ersten Messwert nach dem Update. Alte Graphen enthalten keine vollständige Statushistorie. Die Zeitabschnitte bleiben unabhängig von der Verdichtung der Graphen bis zu fünf Jahre auswertbar. Die Auswahl nutzt die aktuelle Gerätezuordnung. Beim Löschen eines Sensors werden auch dessen Berichtszeiten gelöscht.

### Automatischer Versand

Unter **Berichte → Automatischer Versand** können Administratoren einen gemeinsamen Versandplan einrichten. Er ist zunächst ausgeschaltet und verwendet den aktivierten SMTP-Zugang unter **Alarme → Benachrichtigungen → E-Mail**. Ohne eigene Empfänger gelten die Standardempfänger der Alarmmails.

Wähle Bereich, SLA-Ziel und Versandstunde in Europe/Berlin. Wegen der Zeitumstellung steht 02 Uhr nicht zur Auswahl. Die E-Mail enthält eine Zusammenfassung sowie PDF und CSV als Anhänge.

| Versand | Berichtszeitraum |
| --- | --- |
| Täglich | Vortag |
| Montags | Vorwoche von Montag bis Sonntag |
| Am Monatsersten | Vormonat |

Nach dem Speichern gilt der nächste reguläre Termin. Nach einer längeren Unterbrechung wird nur die zuletzt fällige Ausgabe nachgeholt. Bei Versandfehlern versucht BorstiMon es zweimal im Abstand von jeweils 15 Minuten erneut. Der Dialog zeigt den letzten erfolgreichen Versand, den nächsten Termin und etwaige Fehler. Prüfe den Versandplan auch nach einer Wiederherstellung aus einer älteren Sicherung.

## Automatische Geräteerkennung

Auf **Dashboard** und **Geräte** sehen Administratoren an **Geräte erkennen**, wie viele neue Adressen vorliegen. Solange eine dieser Ansichten sichtbar ist, aktualisiert BorstiMon die Zahl etwa einmal pro Minute. Beim Öffnen des Dialogs liest der Server die Quellen erneut ein.

1. Lass den Netzfilter leer oder grenze die Liste beispielsweise auf `192.168.10.0/24` ein und wähle **Neu einlesen**. Das erneute Einlesen setzt die Auswahl zurück.
2. Prüfe IP-Adresse, MAC-Adresse und vorgeschlagenen Namen. Markiere einzelne Geräte oder alle auswählbaren Treffer. Namen lassen sich direkt ändern.
3. Wähle die Zielgruppe und eine Vorlage. **Erreichbarkeit** startet Ping alle 60 Sekunden. **Ohne Sensoren** legt nur Geräte an. Prüfe gerade bei DHCP-Adressen, welche Geräte die Zugänge und Alarmregeln der Gruppe erhalten sollen.
4. Mit **Auswahl übernehmen** speicherst du die Geräte. Im Ergebnis öffnet der Gerätename direkt die Detailansicht.

Die Erkennung arbeitet passiv. Sie liest über `iproute2` die IPv4-Nachbartabelle des Linux-Servers und optional eine lokale dnsmasq-Lease-Datei. Sie sendet keine Suchpakete oder Zugangsdaten. Ein Eintrag kann veraltet sein. Geräte ohne Eintrag bleiben unsichtbar, insbesondere hinter Routern. Ein Netzfilter durchsucht nur die erfassten Einträge. Die Liste zeigt bis zu 1.000 private IPv4-Adressen je Filter. Voraussetzung für die Nachbartabelle ist ein lesbarer Netlink-Zugang, wie ihn die mitgelieferte systemd-Unit erlaubt.

BorstiMon gleicht numerische IP-Adressen ab. Geräte mit DNS-Namen werden nicht aufgelöst. Widersprüchliche MAC-Adressen sperren die Auswahl. Beim Import prüft der Server die Zuordnung erneut und überspringt vorhandene IP-Adressen. Die Zuordnung ist eine Momentaufnahme. Bei wechselnden DHCP-Adressen empfehlen sich Reservierungen.

### DHCP optional einbinden

Stelle dem Dienstkonto `borstimon` eine lesbare, regelmäßig aktualisierte dnsmasq-Lease-Datei bis 8 MiB bereit. Die ersten vier Spalten enthalten Ablaufzeit als Unix-Zeit oder 0, MAC-Adresse, IPv4-Adresse und Hostname. Abgelaufene Einträge werden übersprungen. Ergänze mit `sudo systemctl edit borstimon` einen eigenen Abschnitt für den tatsächlichen Pfad.

```ini
[Service]
Environment=BORSTIMON_DHCP_LEASES=/var/lib/borstimon/dnsmasq.leases
```

Starte anschließend den Dienst mit `sudo systemctl restart borstimon` neu. Ohne diese Einstellung genügt die Nachbartabelle.

## Gerätevorlagen

Wähle beim Anlegen eines Geräts direkt eine Vorlage oder öffne **Vorlagen** auf dem Dashboard. Dort kannst du Geräte nach Gruppe, Adresse oder Namen filtern und mehrere gemeinsam auswählen. Beim Filtern bleiben gesetzte Häkchen erhalten. Prüfe vor dem Start die Gesamtzahl. Über **… → Vorlage anwenden** ist das aktuelle Gerät vorausgewählt.

| Vorlage | Enthaltene Sensoren |
| --- | --- |
| Erreichbarkeit | Ping |
| Netzwerkgerät · SNMP | Ping und Betriebszeit |
| Server · SNMP | Ping, Betriebszeit, CPU und RAM |
| Linux · SSH | Ping, CPU, RAM und Festplatte `/` |
| Webserver · HTTPS | Ping und Zertifikat auf Port 443 mit 30 und 7 Tagen Restlaufzeit als Schwellen |

**Neue Vorlage** öffnet die Sensorauswahl. Die fünf Standardvorlagen kannst du als Kopie anpassen. Über **… → Als Vorlage speichern** übernimmst du ausgewählte Sensoren eines Geräts samt Intervallen. Pausierte Sensoren sind zunächst abgewählt. Prüfe übernommene HTTPS-Pfade und erwartete Inhalte auf vertrauliche Daten. Vorlagen enthalten weder Anmeldedaten noch Hostschlüssel, Messwerte, Abhängigkeiten oder Alarmregeln.

- SNMP nutzt den wirksamen Zugang des Zielgeräts. Schnittstellen und Speicher werden über den exakten Namen am Ziel neu zugeordnet. Bei der allgemeinen RAM-Vorlage muss genau ein RAM-Eintrag vorhanden sein. Fehlende oder mehrdeutige Ziele erscheinen als Hinweis. Prüfe den Zugang und wende die Vorlage bei Bedarf erneut an.
- SSH übernimmt Dienstnamen und Einhängepunkte wörtlich. Ohne bestätigten Hostschlüssel für den wirksamen Zugang starten die Sensoren pausiert. Prüfe den Schlüssel am Gerät und setze die Sensoren danach fort. Ob der Dienst oder das Laufwerk vorhanden ist, zeigt die erste Messung.
- TCP und DNS verwenden die Adresse des Zielgeräts. Die Vorlage übernimmt Port und bei DNS auch Abfragenamen, Eintragstyp und eine eventuell erwartete IP-Adresse.
- HTTPS übernimmt standardmäßig die Zieladresse. Explizit abweichende virtuelle Hostnamen bleiben erhalten.

Eine Vorlage ergänzt nur fehlende Sensoren. Bestehende Intervalle, Pausen und Messwerte bleiben erhalten. Änderungen an Vorlagen betreffen künftige Anwendungen. Das Löschen einer Vorlage entfernt keine Sensoren. Geräte werden vor dem Anwenden gespeichert. Halte den Dialog bis zum Abschluss offen. **Anhalten** beendet die Verarbeitung nach den laufenden Geräten. Bereits angelegte Geräte und Sensoren bleiben gespeichert. Du kannst dieselbe Vorlage anschließend erneut anwenden.


## Geräte verwalten

Am Gerät unter **… → Gerät bearbeiten** änderst du den Namen, die Adresse oder die Gruppe. Du kannst einen vorhandenen Gruppennamen wählen oder einen neuen eingeben. Beim Verschieben bleiben eigene Zugänge und Geräteregeln erhalten. Geerbte Einstellungen kommen aus der Zielgruppe. Fehlen Zugang oder SSH-Hostbestätigung, pausieren die betroffenen Sensoren. Verlässt das letzte Gerät eine Gruppe, werden deren Einstellungen und Wartungsfenster entfernt.

Eine neue Adresse entfernt die eigenen SNMP- und SSH-Zugänge sowie die bestätigten Hostschlüssel. Alle Sensoren außer Ping pausieren bis zur manuellen Freigabe. Die Historie bleibt erhalten. Bei einem Wechsel von Adresse oder Gruppe beginnt die Alarmbewertung neu. Prüfe vor dem Fortsetzen die geerbten Zugänge, SSH-Hostschlüssel, Schnittstellen und Laufwerke.

Unter **… → Klonen** wählst du die Sensoren für das neue Gerät aus. Anfangs sind alle Sensoren und **Zeitpläne übernehmen** aktiviert. Du kannst einzelne Sensoren abwählen oder mit leerer Auswahl ein Gerät ohne Sensoren anlegen. Intervalle und Messziele werden übernommen. Die Sensoren starten pausiert und ohne Messwerte. Eigene Zugänge, Hostschlüssel, Geräteregeln und Wartungsfenster werden nicht kopiert. Für Klone und Adressänderungen gilt, dass HTTPS-Sensoren mit der bisherigen Geräteadresse als Host der neuen Adresse folgen. Abweichende virtuelle Hostnamen bleiben erhalten.

### Mehrere Geräte und Sensoren bearbeiten

Als Administrator kannst du in **Geräte** und **Sensoren** einzelne Zeilen markieren. **Alle Treffer** bezieht sich auf alle Seiten der gefilterten Liste. Beim Blättern oder Filtern bleibt die Auswahl erhalten. Auch ausgeblendete Einträge zählen mit. Klappe vor dem Speichern die Auswahl im Dialog auf, um die betroffenen Einträge zu prüfen. **Auswahl aufheben** oder ein Wechsel der Ansicht leert die Auswahl.

- Unter **Geräte → Gruppe ändern** verschiebst du bis zu 1.000 Geräte in eine bestehende oder neue Gruppe. Wird eine Gruppe leer, musst du das Entfernen ihrer Zugänge, Alarmregeln und Wartungsfenster bestätigen. Weicht die Gruppenzuordnung oder die Adresse inzwischen ab, bricht der gesamte Vorgang ab.
- **Sensoren bearbeiten** wirkt in der Geräteliste auf alle Sensoren der gewählten Geräte, in der Sensorliste nur auf die markierten Sensoren. Du kannst bis zu 10.000 Sensoren pausieren oder fortsetzen, das Intervall auf 30 Sekunden, 1 oder 5 Minuten setzen und einen Zeitplan zuweisen oder entfernen. **Unverändert** bewahrt die jeweilige Einstellung. Messwerte bleiben erhalten. Fehlt ein Sensor oder der gewählte Zeitplan, wird keine Änderung gespeichert.
- Markiere unter **Sensoren** bis zu 256 Sensoren desselben Geräts und wähle **Kopieren**, um sie auf weiteren Geräten einzurichten. Das funktioniert ohne gespeicherte Vorlage. Die Zuordnung der Messziele folgt den Regeln für Gerätevorlagen. Prüfe insbesondere HTTPS-Pfade und erwartete Inhalte. Vorhandene Sensoren bleiben unverändert. Neue Kopien starten pausiert, ohne Zeitpläne, eigene Zugänge oder Messwerte. Das Ergebnis zeigt Hinweise je Zielgerät. Bereits abgeschlossene Kopien bleiben auch bei einem Abbruch bestehen.

### Geräte aus CSV importieren und exportieren

Öffne **Geräte → CSV importieren**. Über **Beispieldatei** erhältst du eine Vorlage. Verwende UTF-8 und Komma oder Semikolon als Trennzeichen. Pro Datei sind bis zu 1.000 Geräte und 1 MiB möglich.

```csv
Name;Adresse;Gruppe
"Switch; West";192.0.2.10;Netzwerk
Webserver;web.example.org;
```

1. Wähle die Datei. Die Kopfzeile braucht **Name** und **Adresse**. **Gruppe** ist optional. Bei leerer oder fehlender Gruppe gilt die im Dialog eingestellte Gruppe, anfangs **Server**. Auch **Address** und **Group** sind möglich.
2. **Vorschau anzeigen** prüft die Zeilen ohne zu speichern. Fehler, doppelte Adressen und vorhandene Geräte sind gesperrt. Gleiche IP-Adressen in anderer Schreibweise zählen als Duplikate. Bei DNS-Namen ignoriert BorstiMon Großschreibung und den abschließenden Punkt. Es findet keine Namensauflösung statt.
3. Wähle die gewünschten Zeilen und optional eine Gerätevorlage. **Auswahl importieren** prüft die Adressen erneut und legt nur neue Geräte an. Sie erben die Einstellungen ihrer Gruppe. Die Vorlage wird danach je Gerät angewendet. Lass den Dialog offen, bis die Verarbeitung abgeschlossen ist. Ohne Vorlage starten die Geräte ohne Sensoren.

Markiere für den Export Geräte und wähle **CSV exportieren**. Die Datei enthält ausschließlich Name, Adresse und Gruppe. Zum Schutz vor Tabellenformeln erhalten Werte mit führendem `=`, `+`, `-` oder `@` ein vorangestelltes Apostroph. Prüfe diese Werte vor einem erneuten Import.

## Alarme und Benachrichtigungen

Öffne im Seitenmenü **Alarme → Benachrichtigungen**. **Aktive Alarme** zeigt die aktuelle Stufe, die Ursache und die Herkunft der Regel. **Sensor** öffnet die Messwerte. Das **Protokoll** zeigt die letzten 100 Einträge mit Kanal, Anlass und Versandstatus. BorstiMon bewahrt die Ereignisse 30 Tage auf.

### Alarme quittieren und kommentieren

Öffne im Dashboard oder unter **Alarme** die Aktion **Bearbeiten**. Als Administrator kannst du eine Störung quittieren, Kommentare mit bis zu 1.000 Zeichen hinterlassen und einen Administrator als Bearbeiter zuweisen. Schicke jeden Eintrag über die passende Schaltfläche ab. Ein Kommentar kann auch direkt mit der Quittierung oder Zuweisung gespeichert werden. Im Verlauf stehen Zeitpunkt und Benutzername. Lesekonten sehen den Quittierungsstatus, aber keine Kommentare oder Bearbeiter.

Eine Quittierung lässt den Alarm und die Messwerte sichtbar. Sie stoppt Erinnerungen und zeitgesteuerte Eskalationen und verwirft ausstehende Alarmnachrichten für diese Störung. Bereits gestartete Übertragungen können noch ankommen. Bei einer Eskalation von Warnung auf kritisch hebt BorstiMon die Quittierung auf und benachrichtigt wieder gemäß Alarmregel. Der Bearbeiter bleibt zugewiesen. Über **Verlauf → Quittierung aufheben** kannst du den Alarm selbst wieder öffnen. Verworfene Nachrichten werden dabei nicht erneut versandt.

Eine Entwarnung beendet die Störung und wird wie konfiguriert verschickt. Beim nächsten Ausfall beginnt ein neuer Verlauf. Über **Benachrichtigungen → Protokoll → Verlauf** kannst du Einträge nachlesen, solange der zugehörige Zustandswechsel im Protokoll verfügbar ist. Die automatische Bereinigung entfernt Einträge, sobald es weder einen aktiven Alarm noch ein zugehöriges Ereignis gibt.

### Zeitpläne für Sensoren

1. Öffne den Sensor und wähle **Zeitplan → Neuer Zeitplan**.
2. Vergib einen Namen, etwa **Büro**, und wähle die Wochentage, Uhrzeiten und Zeitzone. Speichere den Plan.
3. Bestätige die Auswahl mit **Speichern**. Am nächsten Sensor kannst du denselben Plan direkt auswählen.

Der Beginn zählt mit, das Ende ist ausgeschlossen. Montag 22 Uhr bis 6 Uhr schließt den Dienstagmorgen ein. Gleiche Zeiten stehen für den ganzen ausgewählten Kalendertag. **Europe/Berlin** berücksichtigt die Zeitumstellung. **UTC** arbeitet ganzjährig ohne Umstellung.

Außerhalb des Plans pausieren Messungen, Alarmauswertung und Benachrichtigungen für den Sensor. Im Graphen entstehen Lücken. Aktive Alarme bleiben gespeichert und sind während der Pause ausgeblendet. Der Sensor blockiert in dieser Zeit keine abhängigen Geräte. Eine manuelle Pause bleibt auch beim nächsten Zeitfenster bestehen.

Unter **Alarme → Benachrichtigungen → Zeitpläne** siehst du die Anzahl der zugeordneten Sensoren. Änderungen gelten für alle Sensoren eines Plans. Zum Entfernen der Zuordnung wähle am Sensor **Zeitplan ändern → Rund um die Uhr**. Unbenutzte Pläne lassen sich zentral löschen. Neue Sensoren starten ohne zeitliche Einschränkung. Beim Klonen eines Geräts kannst du die Zuordnungen übernehmen.

### Abhängigkeiten

Wähle beim Anlegen oder Bearbeiten eines Geräts unter **Abhängig von** einen Sensor eines anderen Geräts. Beispiel für ein Rack mit einem Switch und mehreren Servern:

1. Lege am Switch einen Ping-Sensor an.
2. Wähle diesen Ping bei jedem angeschlossenen Server als Abhängigkeit.
3. Bei vollständigem Paketverlust bleibt der Alarm des Switches sichtbar. BorstiMon markiert die betroffenen Server im Gerätebaum, nennt den Auslöser am Gerät und unterdrückt Folgealarme und deren Benachrichtigungen. Die Messwerte laufen weiter.

Jedes Gerät kann einen übergeordneten Sensor haben. Abhängigkeiten gelten über mehrere Ebenen. Schleifen sind ausgeschlossen. Als Ausfall gelten ein Messfehler, vollständiger Paketverlust, eine inaktive Schnittstelle oder ein inaktiver systemd-Dienst. Ein überschrittener Messwert allein sperrt keine anderen Geräte.

Die Alarmauswertung wartet bei abhängigen Geräten auf eine aktuelle Prüfung der übergeordneten Sensoren, höchstens bis zum längsten zugehörigen Intervall plus 25 Sekunden nach dem Messzeitpunkt. So kann sie auch einen später gemeldeten Switch-Ausfall berücksichtigen. Nach Wiederherstellung entscheidet die nächste Messung des abhängigen Geräts. Bereits versandte Nachrichten können nicht zurückgenommen werden. Pausierte Sensoren unterdrücken keine Alarme. Ausfallmeldungen älter als zwei Intervalle plus 30 Sekunden verlieren ihre Sperrwirkung. Beim Löschen des übergeordneten Sensors entfällt die direkte Abhängigkeit.

### Alarmregeln und Vererbung

Die globale Regel **Sensorstatus** ist bei der ersten Einrichtung aktiv. Sie erfasst Fehler, inaktive Schnittstellen und systemd-Dienste, Paketverlust und die vorhandene Zertifikatswarnung. Der automatische E-Mail-Versand ist anfangs ausgeschaltet.

1. Öffne **Alarme → Benachrichtigungen → Alarmregeln** oder wähle **… → Alarmregeln** direkt an einer Gruppe im Gerätebaum.
2. Wähle den Bereich und eine Messgröße. Ein Beispiel für **Festplattenbelegung** ist eine Warnung ab 85 % und ein kritischer Alarm ab 95 % nach drei aufeinanderfolgenden auffälligen Messungen.
3. Wähle bei Bedarf **Kleiner oder gleich**, etwa für Resttage eines Zertifikats. Bei numerischen Regeln genügt auch eine einzelne Schwelle. Messwerte genau auf der Schwelle zählen mit.
4. Wähle unter **Sofort benachrichtigen** die gewünschten Kanäle. Für E-Mail kannst du die Standardempfänger übernehmen oder eigene Empfänger eintragen. Entscheide, ob BorstiMon eine Entwarnung senden soll.

Je Messgröße gilt zuerst die Geräteeinstellung, dann die Regel der Gerätegruppe und schließlich die globale Regel. Neue Geräte erben die Regeln automatisch. Eine ausgeschaltete eigene Regel unterdrückt die geerbte Regel. **Wieder erben** entfernt die Ausnahme. Einstellungen für andere Messgrößen bleiben erhalten. Eine Änderung wird bei der nächsten Auswertung wirksam.

CPU-, RAM- und Festplattenregeln gelten für SSH und SNMP. Weitere Messgrößen sind Ping-Latenz und Paketverlust, Empfang und Versand in Mbit/s, Betriebszeit in Sekunden, OID-Rohwerte, TCP-Verbindungszeit, DNS- und HTTPS-Antwortzeit sowie Zertifikatsrestlaufzeit. Die Regel für den Sensorstatus arbeitet unabhängig von numerischen Regeln. Bei mehreren OID-Sensoren eines Geräts gilt dieselbe Rohwertregel für alle.

Ohne Erinnerungen und Eskalationsstufen meldet BorstiMon nur Zustandswechsel. Die eingestellte Anzahl von Messungen gilt für den ersten Alarm. Wechsel zwischen Warnung und kritisch sowie die Rückkehr zum Normalzustand werden direkt erfasst. Eine fehlende Zahl erzeugt keine falsche Entwarnung. Messungen und ausstehende Benachrichtigungen werden in PostgreSQL gespeichert.

### Microsoft Teams, Telegram und Webhooks

Öffne als Administrator **Alarme → Benachrichtigungen → Kanäle → Kanal hinzufügen**. Gib dem Ziel einen eindeutigen Namen, etwa „Leitstelle“. Du kannst mehrere Ziele desselben Typs anlegen. Diese Kanäle funktionieren unabhängig von SMTP.

| Kanal | Einrichtung |
| --- | --- |
| Microsoft Teams | Erstelle in Teams einen Workflow, der Webhook-Anfragen ohne Microsoft-Anmeldung annimmt und die mitgelieferte Adaptive Card im gewünschten Chat oder Kanal veröffentlicht. Füge die HTTPS-Adresse des Triggers ein. Halte die vollständige URL geheim. |
| Telegram | Starte den Chat mit dem Bot oder füge ihn mit Senderecht zur Gruppe hinzu. Trage das Bot-Token und die numerische Chat-ID ein. Für öffentliche Kanäle geht auch `@kanalname`. |
| Webhook | Trage die HTTPS-Adresse und bei Bedarf ein Bearer-Token ein. Das Ziel muss JSON per POST annehmen und mit einem HTTP-Status von 200 bis 299 antworten. BorstiMon folgt keinen Weiterleitungen. |

Speichere den Kanal und wähle **Testen**. Die bestätigte Testnachricht geht auch an ausgeschaltete Kanäle. **Vom Dienst angenommen** bestätigt die Annahme der Anfrage. Prüfe im Ziel, ob die Nachricht dort erscheint. Aktiviere den automatischen Versand und wähle das Ziel in einer Alarmregel aus. Vorhandene Regeln behalten beim Update ihre bisherigen E-Mail-Einstellungen.

BorstiMon speichert Adressen, Token und Chat-IDs verschlüsselt. Beim Bearbeiten bleiben die Zugangsfelder leer. Lass sie unverändert, um den Zugang zu behalten, oder gib zum Wechsel alle Daten des Ziels neu ein. Beim Zielwechsel oder Ausschalten verwirft BorstiMon die ausstehenden Nachrichten dieses Kanals. Entferne einen Kanal vor dem Löschen aus allen Regeln und Stufen.

Ein Webhook enthält `event_id`, `incident_id`, `device_id`, `source`, `rule_id`, `event`, `stage`, `level`, `title`, `reason` und `time` (RFC 3339). `event` unterscheidet Zustandswechsel (`change`), Eskalation (`escalation`), Erinnerung (`reminder`) und Test (`test`). `level` ist 0 für Entwarnung, 1 für Warnung, 2 für kritisch und 3 für Tests. `stage` beginnt bei 0. Für die Zuordnung zur Störung dient `incident_id`. Erkenne wiederholte Zustellversuche an derselben `event_id`. Bei Tests sind die IDs 0.

### Erinnerungen und Eskalationsstufen

Öffne in der Alarmregel **Erinnerungen und Eskalationsstufen**. Die Einstellungen werden zusammen mit der Regel vererbt. Standardmäßig gibt es keine Stufen und das Erinnerungsintervall ist 0 (aus).

- Lege bis zu drei Stufen mit steigenden Zeiten von 1 bis 10.080 Minuten seit Alarmbeginn an. Wähle pro Stufe mindestens einen Kanal oder trage eigene E-Mail-Empfänger ein. E-Mail setzt aktivierten SMTP-Versand voraus.
- Jede Stufe benachrichtigt ihre eigenen Ziele. Erinnerungen gehen im eingestellten Abstand an alle bisherigen Ziele. Eine neue Stufe oder ein Wechsel der Alarmstärke startet das Erinnerungsintervall neu. Bei gleichzeitigem Termin hat die Stufe Vorrang.
- Eine Quittierung stoppt beide Funktionen. Bei aktivierter Entwarnung informiert BorstiMon nach der Behebung auch die Ziele der bereits erreichten Stufen.
- Der Zeitplan bleibt nach einem Neustart erhalten. Während Wartung, Sensorpausen, gesperrten Abhängigkeiten und außerhalb der Messzeiten ruht der Versand. Die Zeit seit Alarmbeginn läuft weiter. Bei mehreren überfälligen Stufen fasst BorstiMon deren Ziele zusammen und überspringt verpasste Erinnerungsintervalle.

**Beispiel für die Bereitschaft**

Wähle Teams als sofortiges Ziel, Telegram für Stufe 1 nach 15 Minuten und einen Webhook für Stufe 2 nach 30 Minuten. Bei einem Erinnerungsintervall von 10 Minuten erinnert BorstiMon nach 10 Minuten in Teams und nach 25 Minuten in Teams und Telegram. Bleibt die Störung offen und unquittiert, erhalten ab Minute 40 alle drei Ziele die Erinnerungen.

Die Versandwege arbeiten unabhängig voneinander. Bei Fehlern folgen bis zu vier weitere Versuche nach 1, 4, 9 und 16 Minuten. Das Protokoll zeigt Fehler und den nächsten Versuch an.

### E-Mail einrichten

Öffne **Alarme → Benachrichtigungen → E-Mail**. Trage SMTP-Server, Port, Absender und bis zu 20 durch Kommas getrennte Empfänger ein. BorstiMon unterstützt STARTTLS (typisch Port 587) und direktes TLS (typisch Port 465) mit Zertifikatsprüfung. Für die optionale Anmeldung benötigt der Server AUTH PLAIN über die verschlüsselte Verbindung. Ein leeres Passwortfeld behält das gespeicherte Passwort bei unverändertem Zugang. Bei einem Server-, Port-, Verschlüsselungs- oder Benutzerwechsel muss das Passwort neu eingegeben werden.

Speichere die Einstellungen und verwende **Testmail senden**. Die Testmail geht nach Bestätigung an die gespeicherten Standardempfänger. Aktiviere anschließend den automatischen Versand und speichere erneut. Frühere Ereignisse ohne Versand werden nicht nachträglich verschickt. **An SMTP übergeben** bestätigt die Annahme durch den Mailserver.

### Wartungsfenster

Unter **Alarme → Benachrichtigungen → Wartung** kannst du ein einmaliges Fenster für alle Geräte, eine Gruppe oder ein Gerät planen. Beginn und Ende werden in der lokalen Zeitzone des Browsers eingegeben. Während der Wartung laufen Messungen und Graphen weiter. BorstiMon unterdrückt die Alarmauswertung und den automatischen Versand im betroffenen Bereich. Bereits aktive Alarme bleiben sichtbar. Nach dem Ende zählt die nächste reguläre Messung. Bei überlappenden Fenstern endet die Unterdrückung erst mit dem letzten Fenster.

## TCP-Port und DNS überwachen

Wähle am Gerät **Sensor hinzufügen → TCP-Port** oder **DNS-Abfrage**. Du brauchst dafür keinen SNMP- oder SSH-Zugang. **Jetzt testen** zeigt eine einzelne Probe ohne Speicherung. Mit **Sensor hinzufügen** startet die regelmäßige Messung, auch wenn der Dienst gerade nicht erreichbar ist.

### TCP-Port

Gib den Port des Dienstes ein, etwa 22 für SSH oder 443 für HTTPS. BorstiMon öffnet eine TCP-Verbindung zum Gerät, misst die Zeit bis zum Verbindungsaufbau in Millisekunden und schließt die Verbindung ohne Anwendungsdaten. Ein offener Port bestätigt nur den Verbindungsaufbau. Für die Prüfung einer Webseite oder eines Zertifikats gibt es eigene HTTPS-Sensoren.

### DNS-Abfrage

1. Wähle den DNS-Server als Gerät. Gib im Sensor den abzufragenden Namen ein, zum Beispiel `intranet.example.org`.
2. Wähle **A · IPv4** oder **AAAA · IPv6** und den Port des DNS-Servers. Die Vorgabe ist 53.
3. Trage bei Bedarf eine erwartete IP-Adresse ein. Bei mehreren Antworten genügt ein Treffer. Ohne Vorgabe muss der Server mindestens eine passende Adresse liefern.

BorstiMon fragt den Namen direkt beim ausgewählten Server per UDP ab. Bei einer gekürzten Antwort prüft es erneut über TCP. Es berücksichtigt CNAME-Verweise innerhalb der Antwort und zeigt bis zu acht zurückgegebene Adressen an. Für den Vergleich mit der erwarteten Adresse zählt die gesamte Antwort. Ein unbekannter Name, eine fehlende oder abweichende Adresse und Serverfehler lösen einen Sensorfehler aus.

Beide Prüfungen haben ein Zeitlimit von fünf Sekunden. Der Graph zeigt die Verbindungs- oder Antwortzeit. Unter **Alarme → Benachrichtigungen → Alarmregeln** kannst du zusätzlich Schwellwerte in Millisekunden festlegen. Pro Gerät gilt eine Regel je Messgröße für alle zugehörigen Sensoren. Den Port und bei DNS auch Namen und Eintragstyp legst du beim Erstellen fest. Für ein anderes Messziel lege einen neuen Sensor an, damit die Historie getrennt bleibt. Intervall und erwartete IP-Adresse kannst du nachträglich ändern.

## HTTPS überwachen

1. Lege ein Gerät mit der IP-Adresse oder dem DNS-Namen des Servers an. Wähle **Sensor hinzufügen → HTTPS → Zertifikat** oder **Inhaltsprüfung**.
2. Übernimm den Servernamen und Port 443 oder trage die gewünschte Website und ihren Port ein. Der Verbindungsaufbau erfolgt immer zur Geräteadresse. Bei mehreren Websites auf einer IP bestimmt der Servername, welches Zertifikat und welche Seite BorstiMon prüft.
3. Probiere die Einstellungen über **Jetzt testen** aus. Dabei wird kein Messwert gespeichert. Mit **Sensor hinzufügen** startest du die regelmäßige Messung.

### Zertifikat

BorstiMon prüft beim TLS-Verbindungsaufbau den Servernamen, die Gültigkeit und die Vertrauenskette. Der Graph zeigt die Restlaufzeit des Serverzertifikats in Tagen. Die Detailansicht nennt Ablaufzeit und Aussteller, sofern verfügbar. Die Standardwerte sind eine Warnung bei höchstens 30 Tagen und ein Fehler bei höchstens 7 Tagen Restlaufzeit. Ungültige Zertifikate lösen unabhängig davon einen Fehler aus.

Beide HTTPS-Sensoren verwenden mindestens TLS 1.2 und den Zertifikatsspeicher des Monitoring-Servers. Bei einer internen Zertifizierungsstelle muss deren Stammzertifikat dort vertrauenswürdig sein. Starte BorstiMon nach einer Änderung am Zertifikatsspeicher neu.

### Inhaltsprüfung

Gib einen Pfad wie `/status` und einen Text wie `Betriebsbereit` an. Für eine erfolgreiche Prüfung muss die letzte HTTP-Antwort einen 2xx-Status haben und den Text mit genau dieser Groß- und Kleinschreibung enthalten. Der Graph zeigt die Antwortzeit in Millisekunden. Die Detailansicht zeigt den HTTP-Status und den Texttreffer.

BorstiMon führt einen GET-Aufruf aus und liest den Antworttext ohne JavaScript-Ausführung. Es folgt bis zu fünf HTTPS-Weiterleitungen auf demselben Host und Port. Für die gesamte Prüfung gelten zehn Sekunden und für den Antwortinhalt höchstens 2 MiB. Bei einer fehlgeschlagenen Zertifikatsprüfung wird kein Seiteninhalt abgerufen.

Pfad und Suchtext sind für Nutzer der Oberfläche und der API sichtbar. Trage dort keine Zugangsdaten oder Tokens ein. BorstiMon speichert keine Antwortinhalte. Über **Bearbeiten** kannst du Suchtext, Schwellen oder Intervall ändern. Für ein anderes Ziel oder einen anderen Pfad legst du einen neuen Sensor mit eigener Historie an.

## Linux über SSH überwachen

1. Wähle im Gerätebaum **… → SSH einrichten** neben dem Gruppennamen oder am Gerät.
2. Trage Benutzername und TCP-Port ein. Wähle einen privaten SSH-Schlüssel mit optionaler Passphrase oder ein Passwort. Der öffentliche Schlüssel muss bei Schlüsselanmeldung auf den Zielgeräten hinterlegt sein.
3. Wähle bei einer Gruppe ein Testgerät. Vergleiche den angezeigten SHA256-Fingerabdruck über einen unabhängigen, vertrauenswürdigen Weg mit dem Hostschlüssel des Zielgeräts. Bestätige nur eine Übereinstimmung. Die Anmeldung erfolgt erst nach dieser Prüfung.
4. Öffne am Gerät **Sensor hinzufügen → SSH · Linux**. Wähle den Sensortyp, markiere die gewünschten Dienste oder Dateisysteme und bestätige das Intervall.

**SSH · Geerbt** bedeutet, dass Benutzername, Port und Anmeldung von der Gruppe kommen. Neue Geräte übernehmen diese Einstellungen automatisch. Der Hostschlüssel wird je Gerät und Port bestätigt. Bei Änderungen des Schlüssels pausiert die Anmeldung bis zur erneuten Prüfung unter **SSH → Hostschlüssel prüfen**. Bei einem neuen Gruppenport kann eine erneute Bestätigung an weiteren Geräten nötig sein.

**SSH · Eigener Zugang** hat Vorrang. Mit **Von Gruppe erben** prüft BorstiMon zuerst den Gruppenzugang und entfernt dann die Ausnahme. Die Messhistorie bleibt erhalten. SSH und SNMP lassen sich unabhängig konfigurieren und auf demselben Gerät kombinieren.

| Sensor | Messung |
| --- | --- |
| systemd-Dienste | Suche nach der gewünschten `.service`-Unit. BorstiMon liest geladene Dienste und installierte Unit-Dateien über `systemctl`. Aktiv und neu ladend zählen als 100 %, alle anderen bekannten Zustände als 0 %. Der Graph zeigt den Anteil aktiver Messungen im Zeitabschnitt. Bei Abfragefehlern entsteht eine Lücke. |
| CPU | Gesamtauslastung über zwei Messungen aus `/proc/stat` mit einer Sekunde Abstand. Leerlauf und E/A-Wartezeit zählen als unbeschäftigt. |
| Arbeitsspeicher | Belegung aus `MemTotal` abzüglich `MemAvailable` in `/proc/meminfo`. |
| Festplatten | Pro ausgewähltem Einhängepunkt ein Sensor. GNU `df` liefert Größe und Belegung in Byte. Die Anzeige berechnet den freien Anteil aus Gesamtgröße minus Belegung, einschließlich reservierter Blöcke. `tmpfs` und `devtmpfs` sind ausgenommen. |

Verwende einen eigenen, unprivilegierten Monitoring-Benutzer mit Zugriff auf die benötigten Lesebefehle. BorstiMon führt nur fest vorgegebene Befehle ohne `sudo` aus. Für CPU und RAM werden `head`, `sleep` und `cat` benötigt. Der SSH-Server muss die Ausführung dieser Befehle erlauben. Für systemd-Dienste muss der systemweite Dienstmanager erreichbar sein.

## SNMPv3 und SNMPv2c einrichten

Wähle am Gerät **… → SNMP einrichten** oder öffne die Einstellungen einer Gruppe. Ein neuer Zugang verwendet zunächst SNMPv3 mit SHA-256 und AES-128. Bestehende SNMPv2c-Zugänge bleiben beim Update erhalten. Ein Wechsel der Version gilt für alle SNMP-Sensoren, den Browser, die Ressourcen- und Schnittstellenerkennung sowie die Anwendung von Vorlagen am jeweiligen Gerät.

- **SNMPv3** benötigt einen Benutzer mit Leserechten und ein Authentifizierungspasswort. Wähle passend zum Gerät SHA-1, SHA-224, SHA-256, SHA-384 oder SHA-512. Für `authPriv` wähle AES-128, AES-192 oder AES-256 und gib das Verschlüsselungspasswort ein. Beide Passwörter müssen jeweils 8 bis 255 Byte lang sein. Für `authNoPriv` wähle **Keine** unter **Verschlüsselung**. Dann sind die Messwerte unverschlüsselt. Ein Zugang ohne Authentifizierung wird bei v3 nicht angeboten.
- **Kontext** bleibt normalerweise leer. Benutzername und Kontext dürfen jeweils bis zu 32 Byte lang sein.
- **SNMPv2c** verwendet die Lese-Community. BorstiMon wechselt bei einem fehlgeschlagenen v3-Zugang nicht automatisch zu v2c.

BorstiMon prüft den Zugang mit einer Abfrage von `sysUpTime.0`. Erst bei erfolgreicher Abfrage ersetzt es den bisherigen Zugang. Die Zugangsdaten sind verschlüsselt gespeichert und werden beim Bearbeiten nicht angezeigt. Gib sie zur Änderung vollständig neu ein.

## SNMP-Zugang der Gruppe verwenden

1. Lege ein Gerät an und trage einen Gruppennamen ein. Bei weiteren Geräten kannst du die Gruppe aus der Liste wählen.
2. Klicke im Gerätebaum neben der Gruppe auf **… → SNMP einrichten**. Wähle das Gerät, an dem BorstiMon den Zugang testen soll.
3. Wähle die SNMP-Version und trage den UDP-Port (standardmäßig 161) sowie die Zugangsdaten ein. Wähle **Prüfen und für Gruppe speichern**. BorstiMon prüft nur das ausgewählte Gerät.
4. Geräte ohne eigenen Zugang übernehmen die Einstellungen sofort. Das gilt auch für neue Geräte mit genau demselben Gruppennamen. **SNMP · Geerbt** zeigt dir am Gerät, woher der Zugang stammt.

Ein eigener Zugang hat Vorrang. Beim Update bleiben bestehende Gerätezugänge erhalten. Mit **SNMP · Eigener Zugang → Von Gruppe erben** löschst du die Ausnahme. Sensoren und Historie bleiben dabei erhalten. Bei einem Wechsel des Zugangs beginnt die Berechnung der Datenraten mit einem neuen Zählerstand.

Solange Sensoren den Gruppenzugang benötigen, kannst du ihn ändern, aber nicht entfernen. Mit dem letzten Gerät der Gruppe wird auch ihr Zugang gelöscht.

## CPU, RAM, Festplatten und Betriebszeit

Wähle am Gerät **Sensor hinzufügen** und den gewünschten Typ. BorstiMon ermittelt die verfügbaren Messziele. Bei nur einem Ziel ist es schon ausgewählt. Für mehrere Dateisysteme kannst du die Sensoren gemeinsam anlegen. Das gewählte Intervall gilt für alle markierten Ziele.

| Sensor | Messwert und Datenquelle |
| --- | --- |
| CPU | Mittlere Auslastung aller gemeldeten logischen Prozessoren in Prozent (`hrProcessorLoad`). Fehlt die Tabelle, verwendet BorstiMon 100 % abzüglich `ssCpuIdle`. |
| Arbeitsspeicher | Belegung in Prozent, belegter und freier Speicher sowie Kapazität aus `hrStorageRam`. Ersatzweise werden `memTotalReal` und `memAvailReal` verwendet. Der Umgang mit Caches hängt vom SNMP-Dienst ab. |
| Festplatten | Je ein Sensor pro gewähltem Eintrag für Festplatten, Wechselmedien oder Netzlaufwerke in `hrStorageTable`. Die Belegung wird aus den gemeldeten Zuordnungseinheiten berechnet. Ändert sich die Zuordnung am Index, meldet der Sensor einen Fehler. |
| Betriebszeit | `hrSystemUptime.0` liefert die Systemlaufzeit. Wenn nur `sysUpTime.0` verfügbar ist, heißt der Sensor **SNMP-Laufzeit** und zeigt die Laufzeit des SNMP-Dienstes. Der 32-Bit-Zähler kann nach rund 497 Tagen überlaufen. |

Nach einem Neustart von Net-SNMP kann die erste CPU-Messung etwa eine Minute dauern. Mit **Erneut abfragen** kannst du die Erkennung wiederholen.

Die Standardwerte stammen aus der HOST-RESOURCES-MIB, die Ersatzwerte für CPU und RAM aus der UCD-SNMP-MIB. Die benötigten Zweige müssen am Ziel lesbar sein. Bei Geräten mit herstellerspezifischen Messwerten kannst du eine numerische OID über den SNMP-Browser auswählen.

## Schnittstellen überwachen

1. Lege den Switch, Router oder Server über **Gerät hinzufügen** an.
2. Wähle **Sensor hinzufügen → Schnittstellen und Traffic**. Fehlt der Zugang, fragt BorstiMon nach SNMP-Version, UDP-Port und Zugangsdaten. **Prüfen und für Gerät speichern** testet den Zugang.
3. Filtere die erkannten Schnittstellen nach Portname oder Beschreibung. Wähle einzelne Ports oder **Aktive auswählen**. Bereits angelegte Sensoren sind markiert.
4. Übernimm das Intervall und bestätige die Auswahl. Pro Port wird ein Sensor angelegt. Klicke auf eine Sensorzeile, um die Kurven für Empfang und Versand zu öffnen.

Im Graphen kannst du zwischen Traffic, prozentualer Auslastung, Fehlern und verworfenen Paketen pro Sekunde wechseln. Fehlende Zähler erscheinen als Strich. Die Geschwindigkeit für die Auslastung stammt aus der Schnittstellenerkennung beim Anlegen.

BorstiMon liest IF-MIB und IF-MIB-Erweiterungen aus. Es erkennt bis zu 2.048 Schnittstellen je Gerät und übernimmt bis zu 256 pro Auswahl. Namenswechsel am selben Index führen zu einer Fehlermeldung. Prüfe in diesem Fall die Zuordnung vor einer Neuanlage.

Die erste Abfrage liefert den Zählerstand. Die zweite folgt nach etwa drei Sekunden. Erst dann lässt sich die Datenrate aus der Differenz und der verstrichenen Zeit berechnen. Danach gilt das gewählte Intervall. Neustarts, Zählerrücksetzungen und unbekannte Werte können Lücken erzeugen. Das verhindert irreführende Spitzen. BorstiMon bevorzugt 64-Bit-Zähler. Bei 32-Bit-Zählern muss die Geschwindigkeit bekannt und das Zeitfenster kurz genug sein, um Mehrfachüberläufe auszuschließen.

## SNMP-Browser

Öffne **… → SNMP-Browser** am Gerät. Der Browser startet beim Systemzweig `1.3.6.1.2.1.1`. Du kannst einen Teilbaum seitenweise mit je 64 Einträgen laden, die geladenen Werte filtern oder eine einzelne numerische OID abfragen. Die Oberfläche kennt gängige System- und Schnittstellennamen. Herstellerspezifische OIDs lassen sich über ihre Nummer verwenden. Mit **＋ Sensor** legst du für einen numerischen Eintrag einen Rohwert-Sensor an. Für Bandbreite nutze den Traffic-Sensor, der die Zählerdifferenz berechnet.

## Zugang und Sicherung

SNMPv2c überträgt die Community unverschlüsselt. Verwende für jede Gruppe oder jedes Gerät einen Lesezugang im geschützten Verwaltungsnetz und beschränke ihn am Ziel auf die IP-Adresse von BorstiMon und die benötigten OIDs. BorstiMon verwendet nur Leseoperationen. Vergib Administratorrechte nur an vertrauenswürdige Personen. Wer Geräte anlegen kann, kann die Gruppe wählen und damit SNMP-Anfragen mit dem Gruppenzugang an ein neues Ziel auslösen.

Bei systemd liegt der Schlüssel für die verschlüsselten SNMP-Zugänge, SSH-Anmeldedaten und SMTP-Passwörter unter `/var/lib/borstimon/snmp.key`. Sichere ihn getrennt von der Datenbank. Beim Wiederherstellen müssen diese Datei und die Datenbank zusammenpassen. Ohne den Schlüssel musst du die Zugangsdaten erneut eingeben. Wer Administratorrechte hat, kann auch Hostschlüssel für neue Gruppengeräte bestätigen und damit Anmeldungen am gewählten Ziel auslösen. Im Entwicklungsbetrieb verwendet BorstiMon `.borstimon/snmp.key` im Arbeitsverzeichnis, sofern `STATE_DIRECTORY` nicht gesetzt ist.

## Systemverwaltung und Selbstüberwachung

Unter **System** sehen Administratoren die laufende Version, Dienstlaufzeit, CPU- und RAM-Auslastung des Linux-Servers sowie die Größe der PostgreSQL-Datenbank. Builds mit Git-Metadaten zeigen die Kurzkennung des Commits. Die beiden Kurven verwenden Messungen aus `/proc` im Abstand von fünf Sekunden. Der Dienst behält bis zu fünf Minuten im Arbeitsspeicher. Nach einem Neustart beginnen die Kurven neu.

**Monitoring-Engine** zeigt die Lebenszeichen von Ping-Planung, Planung der SNMP-, SSH-, HTTPS-, TCP- und DNS-Sensoren, Alarmauswertung, Benachrichtigungen und Archivierung. Die Fehlerzähler gelten seit dem Dienststart und betreffen die internen Aufgaben. Sensoralarme bleiben unter **Alarme**. Unter **Wartende Messungen** stehen fällige, noch nicht gestartete Sensoren. Ab 30 Sekunden Rückstand wird die Wartezeit farblich hervorgehoben. Der Versand zeigt wartende Nachrichten und endgültig fehlgeschlagene Nachrichten der letzten 24 Stunden. Ein Ausfall des gesamten Servers erfordert eine unabhängige Überwachung von außen.

### Datensicherung einrichten

Die mitgelieferte systemd-Installation sichert täglich um 03:00 Uhr nach Serverzeit. Mit **System → Zeitplan** änderst du die Uhrzeit oder deaktivierst die Automatik. Der Dienst prüft den Plan einmal pro Minute. Ist die Uhrzeit für heute bereits vorbei, holt er eine fehlende Sicherung nach. Nach einem Fehler wartet die Automatik 30 Minuten. Über **Jetzt sichern** kannst du unabhängig vom Zeitplan einen Lauf im Hintergrund starten und die Seite verlassen. Es läuft immer nur eine Sicherung gleichzeitig.

Der Installer benötigt `pg_dump` und `pg_restore` aus dem PostgreSQL-Client. Der Client muss zur Serverversion passen. Plane Platz für sieben automatische und drei manuelle vollständige Sicherungen sowie einen laufenden Export ein. Erst nach erfolgreichem Abschluss entfernt BorstiMon ältere vollständige Sicherungen derselben Art. Unvollständige Sätze bitte manuell prüfen. Bei Fehlern hilft `sudo journalctl -u borstimon`.

Jede Kennung aus der Systemansicht bezeichnet zwei getrennt aufzubewahrende Teile. Die Uhrzeit in der Kennung ist UTC.

| Pfad bei Standardinstallation | Inhalt |
| --- | --- |
| `/var/backups/borstimon/KENNUNG/` | PostgreSQL-Archiv `database.dump` mit Geräten, Sensoren, Messwerten, Einstellungen, Konten und Regeln sowie `manifest.json` mit SHA-256-Prüfsummen |
| `/var/lib/borstimon/backup-keys/KENNUNG.json` | Schlüssel und gesetzte BorstiMon-Umgebungswerte für Datenbankzugang, Webverzeichnis, DHCP und Sicherungsziel |

Beide Teile sind vertraulich und lokal nicht zusätzlich verschlüsselt. Die Schlüsseldatei kann das PostgreSQL-Passwort enthalten. Kopiere die beiden Teile getrennt auf geschützte externe Speicher. Ein Ausfall des Servers kann sonst alle lokalen Kopien betreffen. Externe Dateien wie DHCP-Leases, lokale systemd-Erweiterungen und die PostgreSQL-Rollen gehören nicht zum Archiv. Sichere individuelle Anpassungen separat. Die Weboberfläche liefert ausschließlich Status und Metadaten.

### Wiederherstellung testen

Verwende nur eigene, vertrauenswürdige Sicherungen. Die Prüfsummen helfen, beschädigte Dateien und vertauschte Schlüssel zu erkennen. Übernimm die Kennung aus **System → Datensicherung**. Für eine ausgelagerte Kopie zuerst beide Teile mit ihren ursprünglichen Namen und Leserechten für `borstimon` an die angegebenen Orte zurücklegen. Die Verzeichnisse benötigen Modus 0700 und die Dateien 0600.

Für den Probelauf bei der Standardinstallation muss der Zielname frei sein. Die Zieldatenbank wird vorher leer angelegt. Das Zielverzeichnis erstellt der Befehl selbst.

```bash
read -r -p "Sicherungskennung eingeben " backup_id
sudo -u borstimon /usr/local/bin/borstimon verify "$backup_id"
sudo -u postgres createdb -O borstimon borstimon_restore
sudo -u borstimon /usr/local/bin/borstimon restore "$backup_id" borstimon_restore /var/lib/borstimon/recovery
sudo -u borstimon psql -X -d borstimon_restore -c 'SELECT count(*) FROM devices'
```

`restore` prüft beide Teile erneut. Der Befehl lehnt den Namen der Quelldatenbank, belegte Datenbanken und vorhandene Zielverzeichnisse ab. Er stellt das Archiv mit `pg_restore` in einer Transaktion wieder her und legt `snmp.key` und `environment.json` im neuen Verzeichnis ab. Alte Sitzungen und ausstehende Alarmauswertungen werden entfernt, ausstehende Benachrichtigungen storniert und laufende Messaufträge zurückgesetzt. Die aktive Installation bleibt unverändert. Nach einem Fehler nur ein vollständig geprüftes Ergebnis verwenden.

**Umschalten im Wiederherstellungsfall** Erst die wiederhergestellten Geräte, Konten, Zeiträume und die gesicherten Einstellungen prüfen. Stoppe den Dienst vor dem Wechsel. Behalte die bisherige Datenbank und eine separat gesicherte Kopie des bisherigen Schlüssels für den Rückweg. Tausche die Datenbank und den zugehörigen Schlüssel immer gemeinsam aus. Für die Standardinstallation kann ein PostgreSQL-Administrator die bisherige Datenbank umbenennen und `borstimon_restore` den Namen `borstimon` geben. Installiere den wiederhergestellten Schlüssel als `/var/lib/borstimon/snmp.key` mit Eigentümer und Gruppe `borstimon` und Modus 0600. Übertrage benötigte Einstellungen aus `environment.json` gezielt in die Dienstkonfiguration. Starte BorstiMon, melde dich erneut an und prüfe aktuelle Messungen, Zugangsdaten und Benachrichtigungen. Für den Rückweg den Dienst stoppen und das bisherige Datenbank-Schlüssel-Paar wieder einsetzen.

Abweichende Installationen müssen `BORSTIMON_DSN`, `BORSTIMON_BACKUP_DIR` und `STATE_DIRECTORY` bei den lokalen Befehlen passend setzen. Für ein anderes Sicherungsziel braucht der Dienst Schreibzugriff über `ReadWritePaths`. Der Export unterstützt die lokale Standardinstallation und einfache PostgreSQL-Verbindungen mit einem Host. Ohne `BORSTIMON_BACKUP_DIR` ist die Sicherungsfunktion im Entwicklungsbetrieb deaktiviert.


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
node --test tests/*.test.cjs
go vet ./...
go test -race ./...
BORSTIMON_TEST_PING=1 BORSTIMON_TEST_DSN="host=/var/run/postgresql dbname=borstimon_test" go test -race -v ./...
```

Der letzte Aufruf benötigt eine eigene Testdatenbank mit Rechten zum Erstellen eines Schemas sowie ICMP-Zugriff auf die Loopback-Adresse. Der Test legt ein temporäres Schema an und löscht es zum Abschluss. Die Integrationstests lassen sich auch einzeln aktivieren. Mit zusätzlichem `BORSTIMON_TEST_BACKUP=1` prüft der Test die Sicherung und Wiederherstellung über zwei temporäre Datenbanken. Dazu braucht die Testrolle das Recht zum Erstellen von Datenbanken sowie Zugriff auf `pg_dump` und `pg_restore`.

### Separate Oberflächendemo

Die lokale Datei [prototype/index.html](prototype/index.html) enthält weiterhin den Entwurf mit simulierten Geräten und Sensoren. Skripte sind weiterhin eine Vorschau. Der laufende Dienst verwendet die oben beschriebenen Ping-, SSH-, HTTPS- und SNMP-Sensoren und liefert keine Demo-Daten aus.

## Lizenz

[GNU Affero General Public License, Version 3](LICENSE)
