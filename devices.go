package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/lib/pq"
)

type deviceInput struct {
	Name, Address, Group string
	Dependency           *int64
	Sources              []int64
	WithoutSchedules     bool
}

func (input *deviceInput) normalize() bool {
	input.Name = strings.TrimSpace(input.Name)
	input.Address = strings.TrimSpace(input.Address)
	input.Group = strings.TrimSpace(input.Group)
	return validTarget(input.Address) && input.Name != "" && input.Group != "" && utf8.RuneCountInString(input.Name) <= 64 && utf8.RuneCountInString(input.Group) <= 48 && !strings.ContainsRune(input.Name+input.Group, 0)
}

func (s sensorEngine) saveDevice(w http.ResponseWriter, r *http.Request) {
	var input deviceInput
	if !decodeLimit(w, r, &input, 256<<10) {
		return
	}
	if (input.Sources != nil || input.WithoutSchedules) && (r.PathValue("id") == "" || r.Method != http.MethodPost || !validSources(input.Sources)) {
		http.Error(w, "Ungültige Sensorauswahl.", 400)
		return
	}
	if !input.normalize() {
		http.Error(w, "Bitte Namen, Gruppe und eine gültige IP-Adresse oder einen DNS-Namen angeben.", 400)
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
	origin, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var old deviceInput
	if origin > 0 {
		err = tx.QueryRowContext(ctx, "SELECT name,address,group_name FROM devices WHERE id=$1 FOR UPDATE", origin).Scan(&old.Name, &old.Address, &old.Group)
		if err != nil {
			fail(w, err)
			return
		}
	}
	id := origin
	if r.Method == "POST" {
		err = tx.QueryRowContext(ctx, "INSERT INTO devices(name,address,group_name) VALUES($1,$2,$3) RETURNING id", input.Name, input.Address, input.Group).Scan(&id)
		if err == nil && origin > 0 {
			var count int
			err = tx.QueryRowContext(ctx, `WITH copied AS (
   INSERT INTO ping_sensors(device_id,interval_s,paused,schedule_id)
   SELECT $1,interval_s,true,CASE WHEN NOT $4::boolean THEN schedule_id END FROM ping_sensors
   WHERE device_id=$2 AND ($3::bigint[] IS NULL OR -id=ANY($3)) RETURNING id),
   other AS (INSERT INTO snmp_sensors(device_id,kind,target,label,speed,interval_s,paused,web_config,network_config,schedule_id)
   SELECT $1,kind,target,label,speed,interval_s,true,web_config,network_config,CASE WHEN NOT $4 THEN schedule_id END
   FROM snmp_sensors WHERE device_id=$2 AND ($3 IS NULL OR id=ANY($3)) RETURNING id)
   SELECT (SELECT count(*) FROM copied)+(SELECT count(*) FROM other)`, id, origin, pq.Array(input.Sources), input.WithoutSchedules).Scan(&count)
			if err == nil && input.Sources != nil && count != len(input.Sources) {
				http.Error(w, "Die Sensorauswahl hat sich geändert. Bitte Gerät erneut öffnen.", 409)
				return
			}
		}
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE devices SET name=$2,address=$3,group_name=$4 WHERE id=$1", id, input.Name, input.Address, input.Group)
		if err == nil && (old.Address != input.Address || old.Group != input.Group) {
			err = resetDevices(ctx, tx, []int64{id}, old.Address != input.Address)
		}
		if err == nil && old.Group != input.Group {
			err = removeEmptyGroups(ctx, tx, []string{old.Group})
		}
	}
	if err == nil && origin > 0 && old.Address != input.Address {
		err = retargetWeb(ctx, tx, id, old.Address, input.Address)
	}
	if err == nil && input.Dependency != nil {
		err = setDependency(ctx, tx, id, *input.Dependency)
		if errors.Is(err, errDependency) {
			http.Error(w, err.Error(), 409)
			return
		}
	}
	var conflict *pq.Error
	if errors.As(err, &conflict) && conflict.Code == "23505" {
		http.Error(w, "Die neue Adresse würde zwei identische Sensorziele ergeben.", 409)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	var raw json.RawMessage
	err = tx.QueryRowContext(ctx, `SELECT json_build_object('id',$1::bigint,'port',(SELECT port FROM snmp_groups WHERE group_name=$2),
    'groupVersion',(SELECT version FROM snmp_groups WHERE group_name=$2),
    'sshPort',(SELECT port FROM ssh_groups WHERE group_name=$2))`, id, input.Group).Scan(&raw)
	if err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		fail(w, err)
		return
	}
	reply(w, raw)
}

func resetDevices(ctx context.Context, tx *sql.Tx, ids []int64, changed bool) error {
	if changed {
		if _, err := tx.ExecContext(ctx, `WITH pins AS (DELETE FROM ssh_hosts WHERE device_id=ANY($1::bigint[])),
   logins AS (DELETE FROM ssh_devices WHERE device_id=ANY($1::bigint[]))
   DELETE FROM snmp_devices WHERE device_id=ANY($1::bigint[])`, pq.Array(ids)); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `WITH p AS (
 UPDATE ping_sensors SET generation=generation+1,busy_until='-infinity',next_run=now() WHERE device_id=ANY($1::bigint[]) RETURNING id),
 s AS (
 UPDATE snmp_sensors t SET generation=generation+1,busy_until='-infinity',baseline=NULL,next_run=now(),
 last_answer=CASE WHEN $2 THEN NULL ELSE last_answer END,
 web_result=CASE WHEN $2 THEN NULL ELSE web_result END,
 paused=paused OR $2 OR CASE WHEN kind IN ('certificate','content','tcp','dns') THEN false
 WHEN starts_with(kind,'ssh_') THEN NOT EXISTS(
  SELECT 1 FROM devices d LEFT JOIN ssh_devices c ON c.device_id=d.id LEFT JOIN ssh_groups g ON g.group_name=d.group_name
  JOIN ssh_hosts h ON h.device_id=d.id AND h.port=coalesce(c.port,g.port) WHERE d.id=t.device_id)
 ELSE NOT EXISTS(SELECT 1 FROM devices d LEFT JOIN snmp_devices c ON c.device_id=d.id LEFT JOIN snmp_groups g ON g.group_name=d.group_name
  WHERE d.id=t.device_id AND coalesce(c.port,g.port) IS NOT NULL) END
 WHERE device_id=ANY($1::bigint[]) RETURNING id),
 inputs AS (DELETE FROM alert_inputs WHERE ping_id IN (SELECT id FROM p) OR sensor_id IN (SELECT id FROM s)),
 states AS (DELETE FROM alert_states WHERE ping_id IN (SELECT id FROM p) OR sensor_id IN (SELECT id FROM s))
 UPDATE alert_events SET delivery='cancelled' WHERE device_id=ANY($1::bigint[]) AND delivery='pending'`, pq.Array(ids), changed)
	return err
}

func retargetWeb(ctx context.Context, tx *sql.Tx, id int64, old, address string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,web_config FROM snmp_sensors WHERE device_id=$1 AND web_config->>'host'=$2 FOR UPDATE`, id, strings.ToLower(old))
	if err != nil {
		return err
	}
	defer rows.Close()
	configs := map[int64]webConfig{}
	for rows.Next() {
		var sensor int64
		var raw []byte
		var cfg webConfig
		if err = rows.Scan(&sensor, &raw); err != nil {
			return err
		}
		if err = json.Unmarshal(raw, &cfg); err != nil {
			return err
		}
		cfg.Host = strings.ToLower(address)
		configs[sensor] = cfg
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for sensor, cfg := range configs {
		raw, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE snmp_sensors SET target=$2,label=$2,web_config=$3 WHERE id=$1`, sensor, cfg.target(), string(raw)); err != nil {
			return err
		}
	}
	return nil
}
