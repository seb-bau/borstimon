package main

import (
	"context"
	"database/sql"
	"errors"
)

const dependencySchema = `
CREATE TABLE IF NOT EXISTS device_dependencies (
 device_id bigint PRIMARY KEY REFERENCES devices ON DELETE CASCADE,
 ping_id bigint REFERENCES ping_sensors ON DELETE CASCADE,
 sensor_id bigint REFERENCES snmp_sensors ON DELETE CASCADE,
 CHECK(num_nonnulls(ping_id,sensor_id)=1)
);
CREATE OR REPLACE VIEW dependency_links AS
 SELECT l.device_id,coalesce(p.device_id,s.device_id) AS parent,
 l.ping_id,l.sensor_id,coalesce(p.paused,s.paused) OR NOT schedule_active(coalesce(p.schedule_id,s.schedule_id),now()) AS paused,
 coalesce(p.interval_s,s.interval_s) AS interval_s,s.kind
 FROM device_dependencies l
 LEFT JOIN ping_sensors p ON p.id=l.ping_id
 LEFT JOIN snmp_sensors s ON s.id=l.sensor_id;
CREATE OR REPLACE VIEW dependency_status AS
 WITH RECURSIVE readings AS (
  SELECT l.*,coalesce(p.measured_at,s.measured_at) AS measured,
   coalesce(p.problem,s.problem,'')<>'' OR coalesce(p.loss,0)=100
   OR (l.kind='traffic' AND s.status=2)
   OR (l.kind='ssh_service' AND s.status IS DISTINCT FROM 1) AS failed
  FROM dependency_links l
  LEFT JOIN LATERAL (SELECT measured_at,problem,loss FROM ping_samples
   WHERE sensor_id=l.ping_id ORDER BY measured_at DESC LIMIT 1) p ON true
  LEFT JOIN LATERAL (SELECT measured_at,problem,status FROM snmp_samples
   WHERE sensor_id=l.sensor_id ORDER BY measured_at DESC LIMIT 1) s ON true
 ), edges AS (
  SELECT device_id,parent,
   CASE WHEN NOT paused AND failed AND measured>now()-(2*interval_s+30)*interval '1 second' THEN parent END AS blocker,
   CASE WHEN paused THEN 'infinity'::timestamptz ELSE
     greatest(measured,now()-(interval_s+25)*interval '1 second') END AS verified
  FROM readings
 ), chain AS (
  SELECT e.device_id,e.blocker,e.verified FROM edges e
  WHERE NOT EXISTS(SELECT 1 FROM edges p WHERE p.device_id=e.parent)
  UNION ALL
  SELECT e.device_id,coalesce(c.blocker,e.blocker),least(c.verified,e.verified)
  FROM edges e JOIN chain c ON c.device_id=e.parent
 )
 SELECT * FROM chain;`

var errDependency = errors.New("Der Sensor fehlt oder die Abhängigkeit würde einen Kreis bilden.")

func setDependency(ctx context.Context, tx *sql.Tx, id, source int64) error {
	if source == 0 {
		_, err := tx.ExecContext(ctx, "DELETE FROM device_dependencies WHERE device_id=$1", id)
		return err
	}
	if source == -1<<63 {
		return errDependency
	}
	var parent int64
	err := tx.QueryRowContext(ctx, `SELECT device_id FROM ping_sensors WHERE id=-$1::bigint
  UNION ALL SELECT device_id FROM snmp_sensors WHERE id=$1`, source).Scan(&parent)
	if errors.Is(err, sql.ErrNoRows) {
		return errDependency
	}
	if err != nil {
		return err
	}
	var cycle bool
	err = tx.QueryRowContext(ctx, `WITH RECURSIVE ancestors(id) AS (
  SELECT $1::bigint UNION SELECT l.parent FROM dependency_links l JOIN ancestors a ON a.id=l.device_id)
  SELECT EXISTS(SELECT 1 FROM ancestors WHERE id=$2)`, parent, id).Scan(&cycle)
	if err != nil {
		return err
	}
	if cycle {
		return errDependency
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO device_dependencies(device_id,ping_id,sensor_id)
  VALUES($1,CASE WHEN $2::bigint<0 THEN -$2 END,CASE WHEN $2>0 THEN $2 END)
  ON CONFLICT(device_id) DO UPDATE SET ping_id=excluded.ping_id,sensor_id=excluded.sensor_id`, id, source)
	return err
}
