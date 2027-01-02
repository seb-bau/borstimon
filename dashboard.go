package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/lib/pq"
)

const dashboardSchema = `
CREATE TABLE IF NOT EXISTS favorites (
 username text NOT NULL REFERENCES accounts ON DELETE CASCADE,
 device_id bigint REFERENCES devices ON DELETE CASCADE,
 ping_id bigint REFERENCES ping_sensors ON DELETE CASCADE,
 sensor_id bigint REFERENCES snmp_sensors ON DELETE CASCADE,
 CHECK (num_nonnulls(device_id,ping_id,sensor_id)=1),
 UNIQUE(username,device_id), UNIQUE(username,ping_id), UNIQUE(username,sensor_id)
);
`

const activeAlarms = `
 FROM alert_states a JOIN alert_rules r ON r.id=a.rule_id
 LEFT JOIN ping_sensors p ON p.id=a.ping_id LEFT JOIN snmp_sensors s ON s.id=a.sensor_id
 JOIN devices d ON d.id=coalesce(p.device_id,s.device_id)
 WHERE a.level>0 AND NOT coalesce(s.paused,p.paused) AND schedule_active(coalesce(s.schedule_id,p.schedule_id),now())
 AND d.id NOT IN (SELECT device_id FROM dependency_status WHERE blocker IS NOT NULL)`

const dashboardQuery = `SELECT json_build_object(
 'favorites',coalesce((SELECT json_agg(json_build_object('device',device_id,'source',coalesce(sensor_id,-ping_id)))
    FROM favorites WHERE username=$1),'[]'),
 'active',coalesce((SELECT json_agg(json_build_object('level',a.level,'since',a.since,
   'device',d.id,'source',a.source,'reason',a.reason,'metric',r.metric,'incident',a.incident_id,'acknowledged',a.acknowledged_at IS NOT NULL)
   ORDER BY a.acknowledged_at IS NULL DESC,a.level DESC,a.since DESC,a.source,a.rule_id)` + activeAlarms + `),'[]'))`

func favorite(db *sql.DB, user account, w http.ResponseWriter, r *http.Request) {
	var body struct{ Device, Source int64 }
	if !decode(w, r, &body) {
		return
	}
	if (body.Device == 0) == (body.Source == 0) || body.Device < 0 || body.Source == -1<<63 {
		http.Error(w, "Bitte ein Gerät oder einen Sensor wählen.", 400)
		return
	}
	var query string
	switch r.Method {
	case "PUT":
		query = `INSERT INTO favorites(username,device_id,ping_id,sensor_id) VALUES(
   $1,nullif($2::bigint,0),CASE WHEN $3::bigint<0 THEN -$3 END,CASE WHEN $3>0 THEN $3 END)
   ON CONFLICT DO NOTHING`
	case "DELETE":
		query = `DELETE FROM favorites WHERE username=$1 AND
   (device_id=nullif($2::bigint,0) OR coalesce(sensor_id,-ping_id)=nullif($3::bigint,0))`
	default:
		w.WriteHeader(405)
		return
	}
	_, err := db.ExecContext(r.Context(), query, user.Username, body.Device, body.Source)
	var conflict *pq.Error
	if errors.As(err, &conflict) && conflict.Code == "23503" {
		http.Error(w, "Gerät oder Sensor nicht mehr vorhanden.", 404)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(204)
}

const trendQuery = `
SELECT json_build_object('now',now(),'series',coalesce(json_object_agg(source,points),'{}'))
FROM (
 SELECT source, json_agg(json_build_array(round(extract(epoch FROM measured_at)*1000),v,other)
    ORDER BY measured_at) AS points
 FROM (SELECT DISTINCT unnest($1::bigint[]) AS source) ids
 CROSS JOIN LATERAL (
  (SELECT measured_at,avg_ms AS v,NULL::double precision AS other
   FROM ping_samples WHERE source<0 AND sensor_id=-source AND measured_at>=now()-interval '1 hour'
   ORDER BY measured_at DESC LIMIT 120)
  UNION ALL
  (SELECT measured_at,incoming,outgoing FROM snmp_samples
   WHERE source>0 AND sensor_id=source AND measured_at>=now()-interval '1 hour'
   ORDER BY measured_at DESC LIMIT 120)
 ) readings GROUP BY source
) grouped`

func trends(db *sql.DB, w http.ResponseWriter, r *http.Request) {
	raw := strings.Split(r.URL.Query().Get("sources"), ",")
	if len(raw) > 48 {
		http.Error(w, "Maximal 48 Sensoren pro Anfrage.", 400)
		return
	}
	ids := make([]int64, len(raw))
	for i, value := range raw {
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil || id == 0 || id == -1<<63 {
			http.Error(w, "Ungültige Sensor-ID.", 400)
			return
		}
		ids[i] = id
	}
	rowJSON(w, db.QueryRowContext(r.Context(), trendQuery, pq.Array(ids)))
}
