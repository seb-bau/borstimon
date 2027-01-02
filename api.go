package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
)

const inventory = `
SELECT COALESCE(json_agg(json_build_object(` + sshInventory + snmpInventory + `
 'pingId',s.id,'dependency',coalesce(dep.sensor_id,-dep.ping_id,0),'blocker',ds.blocker,
 'id',d.id,'name',d.name,'address',d.address,'group',d.group_name,
 'alarm',(SELECT max(level) FROM alert_states WHERE source=-s.id),
 'maintenance',EXISTS(SELECT 1 FROM alert_windows w WHERE w.scope IN ('*','g:'||d.group_name,'d:'||d.id)
   AND now()>=w.starts AND now()<w.ends),
 'schedule',s.schedule_id,'scheduledOff',NOT schedule_active(s.schedule_id,now()),
 'interval',s.interval_s,'paused',s.paused,'busy',s.busy_until>now(),
 'at',p.measured_at,'avg',p.avg_ms,'min',p.min_ms,'max',p.max_ms,
 'loss',p.loss,'problem',p.problem,
 'stale',p.measured_at < now() - (s.interval_s*2+10)*interval '1 second'
 ) ORDER BY d.group_name,d.name,d.id),'[]'::json)
FROM devices d LEFT JOIN snmp_devices c ON c.device_id=d.id
LEFT JOIN snmp_groups g ON g.group_name=d.group_name` + sshJoins + `
LEFT JOIN device_dependencies dep ON dep.device_id=d.id
LEFT JOIN dependency_status ds ON ds.device_id=d.id
LEFT JOIN ping_sensors s ON s.device_id=d.id
LEFT JOIN LATERAL (
 SELECT * FROM ping_samples WHERE sensor_id=s.id ORDER BY measured_at DESC LIMIT 1
) p ON true`

func fail(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Gerät oder Sensor nicht gefunden.", 404)
		return
	}
	log.Printf("Datenbankabfrage: %v", err)
	http.Error(w, "Datenbankfehler. Bitte das Dienstprotokoll prüfen.", 500)
}

func rowJSON(w http.ResponseWriter, row *sql.Row) {
	var data []byte
	if err := row.Scan(&data); err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	return decodeLimit(w, r, target, 16384)
}

func decodeLimit(w http.ResponseWriter, r *http.Request, target any, limit int64) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if decoder.Decode(target) != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "Ungültige Eingabe.", 400)
		return false
	}
	return true
}

func routes(db *sql.DB, web string, key []byte) http.Handler {
	return monitoredRoutes(db, web, key, newMonitor(db, backupStore{}))
}

func monitoredRoutes(db *sql.DB, web string, key []byte, monitor *systemMonitor) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/system", monitor.status)
	mux.HandleFunc("POST /api/system/backup", monitor.backupNow)
	mux.HandleFunc("PUT /api/system/plan", monitor.setPlan)
	for _, file := range []string{"live.html", "live.js", "history.js", "dashboard.js", "system.js", "system.css", "reports.js", "reports.css", "discovery.js", "batch.js", "maps.js", "maps.css", "monitor.css", "accounts.js", "snmp.js", "ssh.js", "https.js", "network.js", "alerts.js", "channels.js", "style.css", "borstimon.webp"} {
		path := "/" + file
		if file == "live.html" {
			path = "/{$}"
		}
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(w, r, filepath.Join(web, file))
		})
	}
	mux.HandleFunc("GET /api/devices", func(w http.ResponseWriter, r *http.Request) {
		rowJSON(w, db.QueryRowContext(r.Context(), inventory))
	})
	deviceRoute := func(pattern string, handle http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id < 1 {
				http.Error(w, "Ungültiges Gerät.", 400)
				return
			}
			handle(w, r)
		})
	}
	service := sensorEngine{db, key}
	service.alertRoutes(mux)
	mux.HandleFunc("GET /api/reports", service.report)
	mux.HandleFunc("GET /api/reports/plan", service.reportSettings)
	mux.HandleFunc("PUT /api/reports/plan", service.reportSettings)
	discovery := discoveryService{db, localInventory}
	mux.HandleFunc("GET /api/discovery", discovery.list)
	mux.HandleFunc("POST /api/discovery", discovery.adopt)
	service.templateRoutes(mux)
	service.mapRoutes(mux)
	deviceRoute("POST /api/devices/{id}/lldp", service.readNeighbors)
	mux.HandleFunc("PUT /api/batch/sensors", service.batchSensors)
	mux.HandleFunc("PUT /api/batch/devices", service.moveDevices)
	mux.HandleFunc("POST /api/batch/csv", service.importCSV)
	deviceRoute("POST /api/devices/{id}/template", service.applyTemplate)
	mux.HandleFunc("POST /api/devices", service.saveDevice)
	deviceRoute("PUT /api/devices/{id}", service.saveDevice)
	deviceRoute("POST /api/devices/{id}/clone", service.saveDevice)
	deviceRoute("POST /api/devices/{id}/network/test", service.networkSensor)
	deviceRoute("POST /api/devices/{id}/network", service.networkSensor)
	deviceRoute("PUT /api/devices/{id}/network/{sensor}", service.networkSensor)
	deviceRoute("POST /api/devices/{id}/https/test", service.webSensor)
	deviceRoute("POST /api/devices/{id}/https", service.webSensor)
	deviceRoute("PUT /api/devices/{id}/https/{sensor}", service.webSensor)
	for _, pattern := range []string{"PUT /api/devices/{id}/ssh", "PUT /api/devices/{id}/group-ssh",
		"DELETE /api/devices/{id}/ssh", "DELETE /api/devices/{id}/group-ssh",
		"POST /api/devices/{id}/ssh/host", "PUT /api/devices/{id}/ssh/host"} {
		deviceRoute(pattern, service.sshAccess)
	}
	deviceRoute("GET /api/devices/{id}/ssh/resources", service.inspectSSH)
	deviceRoute("PUT /api/devices/{id}/snmp", service.configure)
	deviceRoute("PUT /api/devices/{id}/group-snmp", service.configure)
	deviceRoute("DELETE /api/devices/{id}/group-snmp", service.removeAccess)
	deviceRoute("DELETE /api/devices/{id}/snmp", service.removeAccess)
	deviceRoute("GET /api/devices/{id}/snmp/resources", service.inspect)
	deviceRoute("GET /api/devices/{id}/snmp/ports", service.inspect)
	deviceRoute("GET /api/devices/{id}/snmp/browse", service.inspect)
	deviceRoute("POST /api/devices/{id}/sensors", service.add)
	deviceRoute("PUT /api/devices/{id}/sensors/{sensor}", service.update)
	deviceRoute("DELETE /api/devices/{id}/sensors/{sensor}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("sensor"), 10, 64)
		if err != nil || id < 1 {
			http.Error(w, "Ungültiger Sensor.", 400)
			return
		}
		rowJSON(w, db.QueryRowContext(r.Context(), `DELETE FROM snmp_sensors WHERE id=$1 AND device_id=$2 RETURNING json_build_object('id',id)`, id, r.PathValue("id")))
	})
	deviceRoute("GET /api/devices/{id}/history", service.history)
	deviceRoute("PUT /api/devices/{id}/ping", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Interval int
			Paused   bool
		}
		if !decode(w, r, &input) {
			return
		}
		if !validInterval(input.Interval) {
			http.Error(w, "Ungültiges Intervall.", 400)
			return
		}
		rowJSON(w, db.QueryRowContext(r.Context(), `
   INSERT INTO ping_sensors(device_id,interval_s,paused) SELECT id,$2,$3 FROM devices WHERE id=$1
   ON CONFLICT(device_id) DO UPDATE SET interval_s=excluded.interval_s,paused=excluded.paused,
    generation=ping_sensors.generation+1,next_run=now(),busy_until='-infinity'
   RETURNING json_build_object('id',device_id)`, r.PathValue("id"), input.Interval, input.Paused))
	})
	change := func(query string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			res, err := db.ExecContext(r.Context(), query, r.PathValue("id"))
			if err != nil {
				fail(w, err)
				return
			}
			if n, _ := res.RowsAffected(); n == 0 {
				http.Error(w, "Gerät fehlt oder der Sensor ist pausiert oder gerade aktiv.", 409)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}
	deviceRoute("POST /api/devices/{id}/check", change(`UPDATE ping_sensors SET next_run=now() WHERE device_id=$1 AND NOT paused AND schedule_active(schedule_id,now()) AND busy_until<=now()`))
	deviceRoute("DELETE /api/devices/{id}/ping", change(`DELETE FROM ping_sensors WHERE device_id=$1`))
	deviceRoute("DELETE /api/devices/{id}", change(`WITH removed AS (
  DELETE FROM devices WHERE id=$1 RETURNING group_name
 ), obsolete AS (
 SELECT 'd:'||$1::bigint AS scope UNION ALL
 SELECT 'g:'||group_name FROM removed WHERE NOT EXISTS (SELECT 1 FROM devices WHERE group_name=removed.group_name AND id<>$1)
 ), clearedAlerts AS (
 DELETE FROM alert_rules WHERE scope IN (SELECT scope FROM obsolete)
 ), clearedWindows AS (
 DELETE FROM alert_windows WHERE scope IN (SELECT scope FROM obsolete)
 ), clearedSSH AS (
  DELETE FROM ssh_groups g USING removed WHERE g.group_name=removed.group_name
   AND NOT EXISTS (SELECT 1 FROM devices WHERE group_name=g.group_name AND id<>$1)
 ), cleared AS (
  DELETE FROM snmp_groups g USING removed WHERE g.group_name=removed.group_name
   AND NOT EXISTS (SELECT 1 FROM devices WHERE group_name=g.group_name AND id<>$1)
 ) SELECT * FROM removed`))
	secured := protect(db, mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if host != "localhost" && host != "127.0.0.1" {
			http.Error(w, "Nur lokaler Zugriff.", 403)
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			origin := r.Header.Get("Origin")
			if kind != "application/json" || (origin != "" && origin != "http://"+r.Host) {
				http.Error(w, "Anfrage abgelehnt.", 403)
				return
			}
		}
		secured.ServeHTTP(w, r)
	})
}
