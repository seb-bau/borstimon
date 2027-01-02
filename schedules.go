package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/lib/pq"
)

const scheduleSchema = `
CREATE TABLE IF NOT EXISTS sensor_schedules(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 name text NOT NULL UNIQUE,
 days int[] NOT NULL,
 starts int NOT NULL CHECK(starts BETWEEN 0 AND 1439),
 ends int NOT NULL CHECK(ends BETWEEN 0 AND 1439),
 zone text NOT NULL
);
ALTER TABLE ping_sensors ADD COLUMN IF NOT EXISTS schedule_id bigint REFERENCES sensor_schedules;
ALTER TABLE snmp_sensors ADD COLUMN IF NOT EXISTS schedule_id bigint REFERENCES sensor_schedules;
CREATE OR REPLACE FUNCTION schedule_active(plan bigint, instant timestamptz)
RETURNS boolean LANGUAGE plpgsql STABLE COST 10 AS $$
DECLARE
 p sensor_schedules%ROWTYPE;
 local_time timestamp;
 day_number int;
 minute_number int;
BEGIN
 IF plan IS NULL THEN RETURN true; END IF;
 SELECT * INTO p FROM sensor_schedules WHERE id=plan;
 IF NOT FOUND THEN RETURN false; END IF;
 local_time := instant AT TIME ZONE p.zone;
 day_number := extract(isodow FROM local_time);
 minute_number := extract(hour FROM local_time)*60+extract(minute FROM local_time);
 IF p.starts=p.ends THEN RETURN day_number=ANY(p.days); END IF;
 IF p.starts<p.ends THEN
  RETURN day_number=ANY(p.days) AND minute_number>=p.starts AND minute_number<p.ends;
 END IF;
 RETURN (day_number=ANY(p.days) AND minute_number>=p.starts)
  OR ((day_number+5)%7+1=ANY(p.days) AND minute_number<p.ends);
END;
$$;
`

type schedule struct {
	ID           int64
	Name, Zone   string
	Days         []int64
	Starts, Ends int
}

func (p schedule) valid() bool {
	if p.ID < 0 || p.Name == "" || strings.ContainsRune(p.Name, 0) || utf8.RuneCountInString(p.Name) > 64 ||
		(p.Zone != "Europe/Berlin" && p.Zone != "UTC") || p.Starts < 0 || p.Starts >= 1440 || p.Ends < 0 || p.Ends >= 1440 ||
		len(p.Days) == 0 || len(p.Days) > 7 {
		return false
	}
	var seen [8]bool
	for _, day := range p.Days {
		if day < 1 || day > 7 || seen[day] {
			return false
		}
		seen[day] = true
	}
	return true
}

func (s sensorEngine) schedules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if r.Method == http.MethodGet {
		rowJSON(w, s.db.QueryRowContext(ctx, `SELECT coalesce(json_agg(p ORDER BY name),'[]') FROM (
 SELECT s.*, (SELECT count(*) FROM ping_sensors WHERE schedule_id=s.id)
  +(SELECT count(*) FROM snmp_sensors WHERE schedule_id=s.id) AS sensors
 FROM sensor_schedules s) p`))
		return
	}
	var p schedule
	if !decode(w, r, &p) {
		return
	}
	p.Name = strings.TrimSpace(p.Name)
	if r.Method != http.MethodDelete && !p.valid() {
		http.Error(w, "Bitte Name, Wochentage, Uhrzeiten und Zeitzone prüfen.", 400)
		return
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(72450311)"); err != nil {
		fail(w, err)
		return
	}
	if r.Method == http.MethodDelete {
		result, err := tx.ExecContext(ctx, `DELETE FROM sensor_schedules WHERE id=$1
 AND NOT EXISTS(SELECT 1 FROM ping_sensors WHERE schedule_id=$1)
 AND NOT EXISTS(SELECT 1 FROM snmp_sensors WHERE schedule_id=$1)`, p.ID)
		if err != nil {
			fail(w, err)
			return
		}
		if n, _ := result.RowsAffected(); n == 0 {
			http.Error(w, "Zeitplan fehlt oder wird noch verwendet.", 409)
			return
		}
	} else {
		var conflict bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sensor_schedules WHERE name=$1 AND id<>$2)", p.Name, p.ID).Scan(&conflict); err != nil {
			fail(w, err)
			return
		}
		if conflict {
			http.Error(w, "Der Name ist bereits vergeben.", 409)
			return
		}
		if p.ID == 0 {
			err = tx.QueryRowContext(ctx, `INSERT INTO sensor_schedules(name,days,starts,ends,zone) VALUES($1,$2,$3,$4,$5) RETURNING id`, p.Name, pq.Array(p.Days), p.Starts, p.Ends, p.Zone).Scan(&p.ID)
		} else {
			err = tx.QueryRowContext(ctx, `UPDATE sensor_schedules SET name=$1,days=$2,starts=$3,ends=$4,zone=$5 WHERE id=$6 RETURNING id`, p.Name, pq.Array(p.Days), p.Starts, p.Ends, p.Zone, p.ID).Scan(&p.ID)
			if err == nil {
				_, err = tx.ExecContext(ctx, resetSchedule, p.ID, nil)
			}
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, err)
		return
	}
	if r.Method == http.MethodPut {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]int64{"id": p.ID})
		return
	}
	w.WriteHeader(204)
}

const resetSchedule = `WITH ping AS (
 UPDATE ping_sensors SET schedule_id=nullif($1::bigint,0),generation=generation+1,busy_until='-infinity',next_run=now()
 WHERE CASE WHEN $2::bigint IS NULL THEN schedule_id=$1 ELSE id=-$2 END RETURNING -id AS source
), other AS (
 UPDATE snmp_sensors SET schedule_id=nullif($1,0),generation=generation+1,busy_until='-infinity',next_run=now(),baseline=NULL
 WHERE CASE WHEN $2 IS NULL THEN schedule_id=$1 ELSE id=$2 END RETURNING id AS source
), changed AS (SELECT * FROM ping UNION ALL SELECT * FROM other), cleared AS (
 DELETE FROM alert_inputs WHERE coalesce(sensor_id,-ping_id) IN (SELECT source FROM changed)
), reset AS (DELETE FROM alert_states WHERE level=0 AND source IN (SELECT source FROM changed))
SELECT count(*) FROM changed`

func (s sensorEngine) assignSchedule(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Source int64
		ID     *int64
	}
	if !decode(w, r, &input) {
		return
	}
	if input.Source == 0 || input.Source == -1<<63 || input.ID == nil || *input.ID < 0 {
		http.Error(w, "Bitte Sensor und Zeitplan auswählen.", 400)
		return
	}
	ctx := r.Context()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(72450311)"); err != nil {
		fail(w, err)
		return
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, "SELECT $1::bigint=0 OR EXISTS(SELECT 1 FROM sensor_schedules WHERE id=$1)", *input.ID).Scan(&exists); err != nil {
		fail(w, err)
		return
	}
	if !exists {
		http.Error(w, "Zeitplan nicht gefunden.", 404)
		return
	}
	var changed int
	if err = tx.QueryRowContext(ctx, resetSchedule, *input.ID, input.Source).Scan(&changed); err != nil {
		fail(w, err)
		return
	}
	if changed == 0 {
		http.Error(w, "Sensor nicht gefunden.", 404)
		return
	}
	if err = tx.Commit(); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(204)
}
