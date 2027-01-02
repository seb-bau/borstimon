package main

import (
	"context"
	"database/sql"
	"log"
	"time"
)

type sampleStore struct {
	name     string
	channels string
}

var pingStore = sampleStore{"ping", `
 ('avg',avg_ms,coalesce(min_ms,avg_ms),coalesce(max_ms,avg_ms)),
 ('loss',loss,loss,loss)`}

var sensorStore = sampleStore{"snmp", `
 ('incoming',incoming,incoming,incoming),
 ('outgoing',outgoing,outgoing,outgoing),
 ('inErrors',in_errors,in_errors,in_errors),
 ('outErrors',out_errors,out_errors,out_errors),
 ('inDiscards',in_discards,in_discards,in_discards),
 ('outDiscards',out_discards,out_discards,out_discards)`}

func (s sampleStore) archiveSchema() string {
	return `
CREATE TABLE IF NOT EXISTS ` + s.name + `_archive (
 sensor_id bigint NOT NULL REFERENCES ` + s.name + `_sensors ON DELETE CASCADE,
 resolution integer NOT NULL CHECK(resolution IN (300,3600,86400)),
 bucket timestamptz NOT NULL,
 channel text NOT NULL,
 samples bigint NOT NULL CHECK(samples>0),
 total double precision NOT NULL,
 minimum double precision NOT NULL,
 maximum double precision NOT NULL,
 PRIMARY KEY (sensor_id,bucket,resolution,channel)
);
CREATE INDEX IF NOT EXISTS ` + s.name + `_archive_expiry ON ` + s.name + `_archive(resolution,bucket);
`
}

func (s sampleStore) rawValues(table string) string {
	return `SELECT sensor_id,measured_at AS stamp,channel,(value IS NOT NULL)::integer AS samples,value AS total,minimum,maximum
 FROM ` + table + ` CROSS JOIN LATERAL (VALUES ` + s.channels + `) AS metrics(channel,value,minimum,maximum)`
}

type archiveStage struct {
	from, to int
	age      string
}

var archiveStages = []archiveStage{
	{0, 300, "7 days"},
	{300, 3600, "30 days"},
	{3600, 86400, "1 year"},
	{86400, 0, "5 years"},
}

const archiveBatchSize = 4096

func (s sampleStore) compact(ctx context.Context, db *sql.DB, stage archiveStage, limit int) (int, error) {
	table := s.name + "_archive"
	source := table
	order := "bucket"
	values := `SELECT sensor_id,bucket AS stamp,channel,samples,total,minimum,maximum FROM moved`
	if stage.from == 0 {
		source = s.name + "_samples"
		order = "measured_at"
		values = s.rawValues("moved") + " WHERE value IS NOT NULL"
	}
	condition := order + ` < date_bin($2::integer * interval '1 second',
   ((now() AT TIME ZONE 'UTC') - $3::interval) AT TIME ZONE 'UTC','epoch')`
	if stage.from != 0 {
		condition = "resolution=$4 AND " + condition
	}
	query := `WITH moved AS (
 DELETE FROM ` + source + ` WHERE ctid IN (
  SELECT ctid FROM ` + source + ` WHERE ` + condition + `
  ORDER BY ` + order + ` LIMIT $1 FOR UPDATE SKIP LOCKED)
 RETURNING *)`
	args := []any{limit, max(stage.to, stage.from), stage.age}
	if stage.from != 0 {
		args = append(args, stage.from)
	}
	if stage.to != 0 {
		query += `, stored AS (
  INSERT INTO ` + table + ` AS a(sensor_id,resolution,bucket,channel,samples,total,minimum,maximum)
  SELECT sensor_id,$2,date_bin($2 * interval '1 second',stamp,'epoch'),channel,
   sum(samples),sum(total),min(minimum),max(maximum)
  FROM (` + values + `) AS points
  GROUP BY 1,3,4 ORDER BY 1,3,4
  ON CONFLICT(sensor_id,bucket,resolution,channel) DO UPDATE SET
   samples=a.samples+excluded.samples,total=a.total+excluded.total,
   minimum=least(a.minimum,excluded.minimum),maximum=greatest(a.maximum,excluded.maximum))`
	}
	var count int
	err := db.QueryRowContext(ctx, query+" SELECT count(*) FROM moved", args...).Scan(&count)
	return count, err
}

func runArchive(ctx context.Context, db *sql.DB, health *activity) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		delay := time.Minute
		for _, stage := range archiveStages {
			for _, store := range []sampleStore{pingStore, sensorStore} {
				if ctx.Err() != nil {
					return
				}
				n, err := store.compact(ctx, db, stage, archiveBatchSize)
				health.beat(err)
				if err != nil && ctx.Err() == nil {
					log.Printf("Archivierung %s (%d → %d s): %v", store.name, stage.from, stage.to, err)
				} else if n == archiveBatchSize {
					delay = 250 * time.Millisecond
				}
			}
		}
		timer.Reset(delay)
	}
}
