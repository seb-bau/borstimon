package main

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lib/pq"
)

func beginBatch(w http.ResponseWriter, r *http.Request, db *sql.DB) *sql.Tx {
	tx, err := db.BeginTx(r.Context(), nil)
	if err == nil {
		_, err = tx.ExecContext(r.Context(), "SELECT pg_advisory_xact_lock(72450311)")
		if err != nil {
			tx.Rollback()
		}
	}
	if err != nil {
		fail(w, err)
		return nil
	}
	return tx
}

func validSources(sources []int64) bool {
	if len(sources) > 10000 {
		return false
	}
	seen := make(map[int64]bool, len(sources))
	for _, source := range sources {
		if source == 0 || source == -1<<63 || seen[source] {
			return false
		}
		seen[source] = true
	}
	return true
}

const changeSensors = `WITH ping AS (
 UPDATE ping_sensors SET interval_s=coalesce($2,interval_s),paused=coalesce($3,paused),
 schedule_id=CASE WHEN $4::bigint IS NULL THEN schedule_id ELSE nullif($4::bigint,0) END,
 generation=generation+1,busy_until='-infinity',next_run=now()
 WHERE id=ANY($1::bigint[]) AND (($2::int IS NOT NULL AND interval_s<>$2)
 OR ($3::boolean IS NOT NULL AND paused<>$3) OR ($4::bigint IS NOT NULL AND coalesce(schedule_id,0)<>$4::bigint))
 RETURNING -id AS source
), other AS (
 UPDATE snmp_sensors SET interval_s=coalesce($2,interval_s),paused=coalesce($3,paused),
 schedule_id=CASE WHEN $4 IS NULL THEN schedule_id ELSE nullif($4::bigint,0) END,
 generation=generation+1,busy_until='-infinity',next_run=now(),baseline=NULL
 WHERE id=ANY($5::bigint[]) AND (($2 IS NOT NULL AND interval_s<>$2)
 OR ($3 IS NOT NULL AND paused<>$3) OR ($4::bigint IS NOT NULL AND coalesce(schedule_id,0)<>$4::bigint))
 RETURNING id AS source
), changed AS (SELECT * FROM ping UNION ALL SELECT * FROM other), cleared AS (
 DELETE FROM alert_inputs WHERE ($4::bigint IS NOT NULL OR $3 IS TRUE) AND coalesce(sensor_id,-ping_id) IN (SELECT source FROM changed)
), reset AS (DELETE FROM alert_states WHERE level=0 AND ($4::bigint IS NOT NULL OR $3 IS TRUE) AND source IN (SELECT source FROM changed))
SELECT count(*) FROM changed`

func (s sensorEngine) batchSensors(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Sources  []int64
		Paused   *bool
		Interval *int
		Schedule *int64
	}
	if !decodeLimit(w, r, &body, 256<<10) {
		return
	}
	if len(body.Sources) == 0 || !validSources(body.Sources) || body.Interval == nil && body.Paused == nil && body.Schedule == nil || body.Interval != nil && !validInterval(*body.Interval) || body.Schedule != nil && *body.Schedule < 0 {
		http.Error(w, "Bitte Sensoren und mindestens eine gültige Änderung auswählen.", 400)
		return
	}
	ping, other := []int64{}, []int64{}
	for _, id := range body.Sources {
		if id < 0 {
			ping = append(ping, -id)
		} else {
			other = append(other, id)
		}
	}
	ctx := r.Context()
	tx := beginBatch(w, r, s.db)
	if tx == nil {
		return
	}
	defer tx.Rollback()
	var count int
	var valid bool
	err := tx.QueryRowContext(ctx, `WITH p AS (SELECT id FROM ping_sensors WHERE id=ANY($1::bigint[]) ORDER BY id FOR UPDATE),
 s AS (SELECT id FROM snmp_sensors WHERE id=ANY($2::bigint[]) ORDER BY id FOR UPDATE)
 SELECT (SELECT count(*) FROM p)+(SELECT count(*) FROM s),
 coalesce($3::bigint,0)=0 OR EXISTS(SELECT 1 FROM sensor_schedules WHERE id=$3)`, pq.Array(ping), pq.Array(other), body.Schedule).Scan(&count, &valid)
	if err != nil {
		fail(w, err)
		return
	}
	if !valid || count != len(body.Sources) {
		http.Error(w, "Sensor oder Zeitplan fehlt. Bitte die Auswahl aktualisieren.", 409)
		return
	}
	err = tx.QueryRowContext(ctx, changeSensors, pq.Array(ping), body.Interval, body.Paused, body.Schedule, pq.Array(other)).Scan(&count)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]int{"changed": count})
}

func removeEmptyGroups(ctx context.Context, tx *sql.Tx, groups []string) error {
	_, err := tx.ExecContext(ctx, `WITH obsolete AS (SELECT name FROM unnest($1::text[]) AS groups(name)
 WHERE NOT EXISTS (SELECT 1 FROM devices WHERE group_name=groups.name)),
 removed AS (DELETE FROM snmp_groups WHERE group_name IN (SELECT name FROM obsolete)),
 logins AS (DELETE FROM ssh_groups WHERE group_name IN (SELECT name FROM obsolete)),
 rules AS (DELETE FROM alert_rules WHERE scope IN (SELECT 'g:'||name FROM obsolete))
 DELETE FROM alert_windows WHERE scope IN (SELECT 'g:'||name FROM obsolete)`, pq.Array(groups))
	return err
}

func (s sensorEngine) moveDevices(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Devices []struct {
			ID             int64
			Group, Address string
		}
		Group       string
		EmptyGroups []string
	}
	if !decodeLimit(w, r, &body, 1<<20) {
		return
	}
	body.Group = strings.TrimSpace(body.Group)
	if len(body.Devices) < 1 || len(body.Devices) > 1000 || body.Group == "" || strings.ContainsRune(body.Group, 0) || utf8.RuneCountInString(body.Group) > 48 {
		http.Error(w, "Bitte 1 bis 1.000 Geräte und eine Zielgruppe angeben.", 400)
		return
	}
	var ids []int64
	var groups, addresses []string
	for _, d := range body.Devices {
		if d.ID <= 0 || strings.ContainsRune(d.Address+d.Group, 0) {
			http.Error(w, "Ungültiges Gerät.", 400)
			return
		}
		ids = append(ids, d.ID)
		groups = append(groups, d.Group)
		addresses = append(addresses, d.Address)
	}
	if !validSources(ids) {
		http.Error(w, "Geräte dürfen nicht mehrfach ausgewählt werden.", 400)
		return
	}
	ctx := r.Context()
	tx := beginBatch(w, r, s.db)
	if tx == nil {
		return
	}
	defer tx.Rollback()
	var changed pq.Int64Array
	var matches int
	err := tx.QueryRowContext(ctx, `WITH selected AS (
 SELECT d.id,d.group_name FROM devices d JOIN unnest($1::bigint[],$2::text[],$3::text[]) AS requested(id,group_name,address)
 USING(id,group_name,address) ORDER BY d.id FOR UPDATE OF d)
 SELECT count(*),coalesce(array_agg(id) FILTER (WHERE group_name<>$4),'{}') FROM selected`, pq.Array(ids), pq.Array(groups), pq.Array(addresses), body.Group).Scan(&matches, &changed)
	if err != nil {
		fail(w, err)
		return
	}
	if matches != len(ids) {
		http.Error(w, "Die Geräteliste hat sich geändert. Bitte die Auswahl aktualisieren.", 409)
		return
	}
	if _, err = tx.ExecContext(ctx, "UPDATE devices SET group_name=$1 WHERE id=ANY($2)", body.Group, changed); err != nil {
		fail(w, err)
		return
	}
	var empty pq.StringArray
	err = tx.QueryRowContext(ctx, `SELECT ARRAY(SELECT DISTINCT name FROM unnest($1::text[]) AS original(name)
 WHERE NOT EXISTS(SELECT 1 FROM devices WHERE group_name=original.name))`, pq.Array(groups)).Scan(&empty)
	if err != nil {
		fail(w, err)
		return
	}
	slices.Sort(body.EmptyGroups)
	slices.Sort(empty)
	if !slices.Equal(body.EmptyGroups, empty) {
		http.Error(w, "Leere Gruppen und ihre Einstellungen müssen vor dem Verschieben bestätigt werden. Bitte Auswahl aktualisieren.", 409)
		return
	}
	if len(changed) > 0 {
		err = resetDevices(ctx, tx, changed, false)
	}
	if err == nil && len(empty) > 0 {
		err = removeEmptyGroups(ctx, tx, empty)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]int{"changed": len(changed)})
}
