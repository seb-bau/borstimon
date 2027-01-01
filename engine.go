package main

import (
	"context"
	"database/sql"
	"log"
	"sync"
	"time"
)

const schema = `
CREATE TABLE IF NOT EXISTS devices (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 name varchar(64) NOT NULL,
 address varchar(253) NOT NULL,
 group_name varchar(48) NOT NULL
);
CREATE TABLE IF NOT EXISTS ping_sensors (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 device_id bigint NOT NULL UNIQUE REFERENCES devices ON DELETE CASCADE,
 interval_s integer NOT NULL CHECK (interval_s IN (30,60,300)),
 paused boolean NOT NULL DEFAULT false,
 generation bigint NOT NULL DEFAULT 0,
 next_run timestamptz NOT NULL DEFAULT now(),
 busy_until timestamptz NOT NULL DEFAULT '-infinity'
);
CREATE TABLE IF NOT EXISTS ping_samples (
 sensor_id bigint NOT NULL REFERENCES ping_sensors ON DELETE CASCADE,
 measured_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 min_ms double precision, avg_ms double precision, max_ms double precision,
 loss double precision CHECK (loss BETWEEN 0 AND 100),
 problem text NOT NULL,
 PRIMARY KEY (sensor_id, measured_at)
);
CREATE INDEX IF NOT EXISTS ping_expiry ON ping_samples(measured_at);` + snmpSchema + alertSchema + accountSchema + dependencySchema + dashboardSchema

type engine struct {
	db    *sql.DB
	probe func(context.Context, string) result
}

type job struct {
	id, generation int64
	address        string
}

func (e engine) claim(ctx context.Context, limit int) ([]job, error) {
	rows, err := e.db.QueryContext(ctx, `
 WITH due AS (
  SELECT id FROM ping_sensors
  WHERE NOT paused AND next_run <= now() AND busy_until <= now()
  ORDER BY next_run,id LIMIT $1 FOR UPDATE SKIP LOCKED
 )
 UPDATE ping_sensors s SET busy_until=now()+interval '15 seconds',
 next_run=now()+s.interval_s * interval '1 second', generation=s.generation+1
 FROM due,devices d WHERE s.id=due.id AND s.device_id=d.id
 RETURNING s.id,s.generation,d.address`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []job
	for rows.Next() {
		var j job
		if err := rows.Scan(&j.id, &j.generation, &j.address); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

func (e engine) measure(ctx context.Context, j job) error {
	sample := e.probe(ctx, j.address)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := e.db.ExecContext(ctx, `
 WITH finished AS (
  UPDATE ping_sensors SET busy_until='-infinity'
  WHERE id=$1 AND generation=$2 AND NOT paused RETURNING id
 ), recorded AS (
 INSERT INTO ping_samples(sensor_id,min_ms,avg_ms,max_ms,loss,problem)
 SELECT id,$3,$4,$5,$6,$7 FROM finished
 RETURNING sensor_id,measured_at,avg_ms,loss,problem)
 INSERT INTO alert_inputs(ping_id,measured,value,secondary,problem)
 SELECT sensor_id,measured_at,avg_ms,loss,problem FROM recorded`,
		j.id, j.generation, sample.Min, sample.Avg, sample.Max, sample.Loss, sample.Problem)
	return err
}

func (e engine) run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	slots := make(chan struct{}, 64)
	var workers sync.WaitGroup
	defer workers.Wait()
	var cleanup time.Time
	for {
		if time.Now().After(cleanup) {
			res, err := e.db.ExecContext(ctx, `DELETE FROM ping_samples WHERE ctid IN
     (SELECT ctid FROM ping_samples WHERE measured_at < now()-interval '7 days' LIMIT 10000)`)
			cleanup = time.Now().Add(time.Hour)
			if err != nil {
				log.Printf("Aufräumen: %v", err)
			} else if n, _ := res.RowsAffected(); n == 10000 {
				cleanup = time.Now().Add(time.Second)
			}
		}
		if free := cap(slots) - len(slots); free > 0 {
			jobs, err := e.claim(ctx, free)
			if err != nil && ctx.Err() == nil {
				log.Printf("Abfrageplanung: %v", err)
			}
			for _, j := range jobs {
				slots <- struct{}{}
				workers.Add(1)
				go func() {
					defer workers.Done()
					defer func() { <-slots }()
					if err := e.measure(ctx, j); err != nil && ctx.Err() == nil {
						log.Printf("Ping-Sensor %d: %v", j.id, err)
					}
				}()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
