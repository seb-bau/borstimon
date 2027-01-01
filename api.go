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
	"strings"
	"unicode/utf8"
)

const inventory = `
SELECT COALESCE(json_agg(json_build_object(` + sshInventory + snmpInventory + `
 'id',d.id,'name',d.name,'address',d.address,'group',d.group_name,
 'alarm',(SELECT max(level) FROM alert_states WHERE source=-s.id),
 'maintenance',EXISTS(SELECT 1 FROM alert_windows w WHERE w.scope IN ('*','g:'||d.group_name,'d:'||d.id)
   AND now()>=w.starts AND now()<w.ends),
 'interval',s.interval_s,'paused',s.paused,'busy',s.busy_until>now(),
 'at',p.measured_at,'avg',p.avg_ms,'min',p.min_ms,'max',p.max_ms,
 'loss',p.loss,'problem',p.problem,
 'stale',p.measured_at < now() - (s.interval_s*2+10)*interval '1 second'
 ) ORDER BY d.group_name,d.name,d.id),'[]'::json)
FROM devices d LEFT JOIN snmp_devices c ON c.device_id=d.id
LEFT JOIN snmp_groups g ON g.group_name=d.group_name` + sshJoins + `
LEFT JOIN ping_sensors s ON s.device_id=d.id
LEFT JOIN LATERAL (
 SELECT * FROM ping_samples WHERE sensor_id=s.id ORDER BY measured_at DESC LIMIT 1
) p ON true`

const history = `
SELECT json_build_object('now', now(), 'points', COALESCE(json_agg(data ORDER BY bucket),'[]'::json))
FROM (
 SELECT date_bin($3::integer * interval '1 second', measured_at, '2000-01-01'::timestamptz) AS bucket,
 json_build_object('at',max(measured_at),'avg',avg(avg_ms),'loss',avg(loss)) AS data
 FROM ping_samples WHERE sensor_id=(SELECT id FROM ping_sensors WHERE device_id=$1)
 AND measured_at >= now()-$2::integer * interval '1 hour'
 GROUP BY bucket
) buckets`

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
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	decoder.DisallowUnknownFields()
	if decoder.Decode(target) != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "Ungültige Eingabe.", 400)
		return false
	}
	return true
}

func routes(db *sql.DB, web string, key []byte) http.Handler {
	mux := http.NewServeMux()
	for _, file := range []string{"live.html", "live.js", "accounts.js", "snmp.js", "ssh.js", "https.js", "alerts.js", "style.css", "borstimon.webp"} {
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
	mux.HandleFunc("POST /api/devices", func(w http.ResponseWriter, r *http.Request) {
		var input struct{ Name, Address, Group string }
		if !decode(w, r, &input) {
			return
		}
		name := strings.TrimSpace(input.Name)
		address := strings.TrimSpace(input.Address)
		group := strings.TrimSpace(input.Group)
		if !validTarget(address) || name == "" || group == "" || utf8.RuneCountInString(name) > 64 || utf8.RuneCountInString(group) > 48 || strings.ContainsRune(name+group, 0) {
			http.Error(w, "Bitte Namen, Gruppe und eine gültige IP-Adresse oder einen DNS-Namen angeben.", 400)
			return
		}
		rowJSON(w, db.QueryRowContext(r.Context(), `INSERT INTO devices(name,address,group_name) VALUES($1,$2,$3) RETURNING json_build_object('id',id,'port',(SELECT port FROM snmp_groups WHERE group_name=$3),
    'sshPort',(SELECT port FROM ssh_groups WHERE group_name=$3))`, name, address, group))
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
	deviceRoute("GET /api/devices/{id}/history", func(w http.ResponseWriter, r *http.Request) {
		hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
		bucket := map[int]int{1: 5, 24: 300, 168: 1800}[hours]
		if bucket == 0 {
			http.Error(w, "Ungültiger Zeitraum.", 400)
			return
		}
		if sensor := r.URL.Query().Get("sensor"); sensor != "" {
			id, err := strconv.ParseInt(sensor, 10, 64)
			if err != nil || id < 1 {
				http.Error(w, "Ungültiger Sensor.", 400)
				return
			}
			rowJSON(w, db.QueryRowContext(r.Context(), snmpHistory, r.PathValue("id"), hours, bucket, id))
			return
		}
		rowJSON(w, db.QueryRowContext(r.Context(), history, r.PathValue("id"), hours, bucket))
	})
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
	deviceRoute("POST /api/devices/{id}/check", change(`UPDATE ping_sensors SET next_run=now() WHERE device_id=$1 AND NOT paused AND busy_until<=now()`))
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
