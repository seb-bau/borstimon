package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"sync"
	"time"

	snmp "github.com/gosnmp/gosnmp"
)

const snmpSchema = `
CREATE TABLE IF NOT EXISTS snmp_groups(
 group_name varchar(48) PRIMARY KEY,
 port integer NOT NULL CHECK(port BETWEEN 1 AND 65535),
 secret bytea NOT NULL
);
CREATE TABLE IF NOT EXISTS snmp_devices(
 device_id bigint PRIMARY KEY REFERENCES devices ON DELETE CASCADE,
 port integer NOT NULL CHECK(port BETWEEN 1 AND 65535),
 secret bytea NOT NULL
);
CREATE TABLE IF NOT EXISTS snmp_sensors(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 device_id bigint NOT NULL REFERENCES devices ON DELETE CASCADE,
 kind text NOT NULL,
 target text NOT NULL, label text NOT NULL, speed bigint NOT NULL DEFAULT 0,
 interval_s integer NOT NULL CHECK(interval_s IN (30,60,300)),
 paused boolean NOT NULL DEFAULT false, generation bigint NOT NULL DEFAULT 0,
 next_run timestamptz NOT NULL DEFAULT now(), busy_until timestamptz NOT NULL DEFAULT '-infinity',
 baseline jsonb, UNIQUE(device_id,kind,target)
);
ALTER TABLE snmp_sensors
 ADD COLUMN IF NOT EXISTS web_config jsonb,
 ADD COLUMN IF NOT EXISTS web_result jsonb;
DO $migration$
BEGIN
 IF EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid='snmp_sensors'::regclass
    AND confrelid='snmp_devices'::regclass AND conname='snmp_sensors_device_id_fkey') THEN
  ALTER TABLE snmp_sensors DROP CONSTRAINT snmp_sensors_device_id_fkey,
   ADD CONSTRAINT snmp_sensors_device_id_fkey FOREIGN KEY(device_id) REFERENCES devices ON DELETE CASCADE;
 END IF;
 IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid='snmp_sensors'::regclass
   AND conname='sensor_kind_https') THEN
  ALTER TABLE snmp_sensors DROP CONSTRAINT IF EXISTS snmp_sensors_kind_check,
   DROP CONSTRAINT IF EXISTS snmp_resource_kind,
   DROP CONSTRAINT IF EXISTS sensor_kind,
   ADD CONSTRAINT sensor_kind_https CHECK(kind IN ('traffic','oid','cpu','ram','disk','uptime','ssh_cpu','ssh_ram','ssh_disk','ssh_service','certificate','content'));
 END IF;
END $migration$;
CREATE TABLE IF NOT EXISTS snmp_samples(
 sensor_id bigint NOT NULL REFERENCES snmp_sensors ON DELETE CASCADE,
 measured_at timestamptz NOT NULL, incoming double precision, outgoing double precision,
 status integer, problem text NOT NULL, PRIMARY KEY(sensor_id,measured_at)
);
ALTER TABLE snmp_samples
 ADD COLUMN IF NOT EXISTS capacity_bytes double precision,
 ADD COLUMN IF NOT EXISTS used_bytes double precision,
 ADD COLUMN IF NOT EXISTS processors integer,
 ADD COLUMN IF NOT EXISTS in_errors double precision,
 ADD COLUMN IF NOT EXISTS out_errors double precision,
 ADD COLUMN IF NOT EXISTS in_discards double precision,
 ADD COLUMN IF NOT EXISTS out_discards double precision;
CREATE INDEX IF NOT EXISTS snmp_expiry ON snmp_samples(measured_at);` + sshSchema

var eventColumns = [...]string{ifTable + "14", ifTable + "20", ifTable + "13", ifTable + "19"}

type counters struct {
	Events                         [4]*uint64
	At                             time.Time
	In, Out, Uptime, Discontinuity uint64
	Wide                           bool
}

type reading struct {
	web            *webResult
	capacity, used *float64
	processors     *int
	events         [4]*float64
	at             time.Time
	in, out        *float64
	status         int
	problem        string
	baseline       *counters
}

type sensorJob struct {
	web                 webConfig
	id, generation      int64
	kind, target, label string
	speed               uint64
	previous            *counters
}

func (j sensorJob) oids() []string {
	if j.kind == "oid" {
		return []string{j.target}
	}
	var oids []string
	for _, column := range []string{ifX + "1", ifTable + "2", ifTable + "8", ifX + "6", ifX + "10", ifTable + "10", ifTable + "16", ifX + "19"} {
		oids = append(oids, column+"."+j.target)
	}
	for _, column := range eventColumns {
		oids = append(oids, column+"."+j.target)
	}
	return oids
}

func (j sensorJob) sample(data values, now time.Time) reading {
	r := reading{at: now}
	if j.kind == "oid" {
		p := data[j.target]
		if !numeric(p) {
			r.problem = "Kein numerischer Wert für diese OID"
			return r
		}
		value, _ := snmp.ToBigInt(p.Value).Float64()
		r.in = &value
		return r
	}
	port := portDetails(data, j.target)
	if port.Name == "" || port.Name != j.label {
		r.problem = "Schnittstelle geändert oder nicht gefunden. Ports erneut prüfen."
		return r
	}
	r.status = port.Status
	in, out := data[ifX+"6."+j.target], data[ifX+"10."+j.target]
	wide := in.Type == snmp.Counter64 && out.Type == snmp.Counter64
	if !wide {
		in, out = data[ifTable+"10."+j.target], data[ifTable+"16."+j.target]
		if in.Type != snmp.Counter32 || out.Type != snmp.Counter32 {
			r.problem = "Keine lesbaren Oktettzähler"
			return r
		}
	}
	current := &counters{At: now, In: number(in), Out: number(out), Uptime: number(data[uptime]), Discontinuity: number(data[ifX+"19."+j.target]), Wide: wide}
	for i, column := range eventColumns {
		if p := data[column+"."+j.target]; p.Type == snmp.Counter32 {
			count := number(p)
			current.Events[i] = &count
		}
	}
	r.baseline = current
	prev := j.previous
	if prev == nil || prev.Wide != wide || current.Uptime < prev.Uptime || current.Discontinuity != prev.Discontinuity {
		return r
	}
	seconds := now.Sub(prev.At).Seconds()
	if seconds <= 0 {
		return r
	}
	if !wide && (j.speed == 0 || float64(j.speed)*seconds >= 8*(1<<32)) {
		r.problem = "32-Bit-Zähler nicht eindeutig. Intervall verkürzen oder 64-Bit-Zähler verwenden."
		return r
	}
	rate := func(before, after uint64) *float64 {
		if after < before {
			if wide || !present(data[ifX+"19."+j.target]) {
				return nil
			}
			after += 1 << 32
		}
		bps := float64(after-before) * 8 / seconds
		if j.speed > 0 && bps > float64(j.speed)*1.1 {
			return nil
		}
		return &bps
	}
	r.in, r.out = rate(prev.In, current.In), rate(prev.Out, current.Out)
	if r.in == nil || r.out == nil {
		r.in, r.out = nil, nil
		return r
	}
	for i, count := range current.Events {
		if before := prev.Events[i]; count != nil && before != nil && *count >= *before {
			rate := float64(*count-*before) / seconds
			r.events[i] = &rate
		}
	}
	return r
}

type sensorEngine struct {
	db  *sql.DB
	key []byte
}

func (s sensorEngine) save(ctx context.Context, j sensorJob, r reading) error {
	var baseline any
	if r.baseline != nil {
		raw, err := json.Marshal(r.baseline)
		if err != nil {
			return err
		}
		baseline = string(raw)
	}
	var result any
	if r.web != nil {
		raw, err := json.Marshal(r.web)
		if err != nil {
			return err
		}
		result = string(raw)
	}
	_, err := s.db.ExecContext(ctx, `WITH finished AS (
 UPDATE snmp_sensors SET web_result=$16,baseline=$3,busy_until='-infinity',
 next_run=CASE WHEN baseline IS NULL AND $3::jsonb IS NOT NULL THEN now()+interval '3 seconds' ELSE next_run END
 WHERE id=$1 AND generation=$2 AND NOT paused RETURNING id), recorded AS (
 INSERT INTO snmp_samples(sensor_id,measured_at,incoming,outgoing,status,problem,in_errors,out_errors,in_discards,out_discards,capacity_bytes,used_bytes,processors)
 SELECT id,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15 FROM finished
 RETURNING sensor_id,measured_at,incoming,outgoing,status,problem)
 INSERT INTO alert_inputs(sensor_id,measured,value,secondary,status,problem,warning)
 SELECT sensor_id,measured_at,incoming,outgoing,status,problem,coalesce(($16::jsonb->>'warning')::boolean,false)
 FROM recorded`, j.id, j.generation, baseline, r.at, r.in, r.out, r.status, r.problem, r.events[0], r.events[1], r.events[2], r.events[3], r.capacity, r.used, r.processors, result)
	return err
}

const sensorBatch = `(CASE WHEN starts_with(kind,'ssh_') THEN -1
 WHEN kind IN ('certificate','content') THEN id ELSE 0 END)`

func (s sensorEngine) pollDevice(ctx context.Context, id, batchID int64) error {
	rows, err := s.db.QueryContext(ctx, `UPDATE snmp_sensors SET
 busy_until=now()+interval '25 seconds',generation=generation+1,next_run=now()+interval_s*interval '1 second'
 WHERE device_id=$1 AND `+sensorBatch+`=$2 AND NOT paused AND next_run<=now() AND busy_until<=now()
 RETURNING id,generation,kind,target,label,speed,baseline,web_config`, id, batchID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var jobs []sensorJob
	for rows.Next() {
		var j sensorJob
		var raw, web []byte
		if err := rows.Scan(&j.id, &j.generation, &j.kind, &j.target, &j.label, &j.speed, &raw, &web); err != nil {
			return err
		}
		if len(web) > 0 {
			if err := json.Unmarshal(web, &j.web); err != nil {
				return err
			}
		}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &j.previous); err != nil {
				return err
			}
		}
		jobs = append(jobs, j)
	}
	if rows.Err() != nil || len(jobs) == 0 {
		return rows.Err()
	}
	if batchID > 0 {
		return s.pollWeb(ctx, id, jobs[0])
	}
	if batchID < 0 {
		return s.pollLinux(ctx, id, jobs)
	}
	network, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	client, err := s.client(network, id)
	if client != nil {
		defer client.Close()
	}
	var batchJobs []sensorJob
	for _, job := range jobs {
		if job.kind == "traffic" || job.kind == "oid" {
			batchJobs = append(batchJobs, job)
			continue
		}
		sample := reading{at: time.Now(), problem: errRead.Error()}
		if err == nil && network.Err() == nil {
			sample = resourceSample(client, job)
		}
		if saveErr := s.save(ctx, job, sample); saveErr != nil {
			return saveErr
		}
	}
	jobs = batchJobs
	for len(jobs) > 0 {
		oids := []string{uptime}
		batch := jobs[:min(len(jobs), 2)]
		jobs = jobs[len(batch):]
		for _, j := range batch {
			oids = append(oids, j.oids()...)
		}
		var data values
		batchErr := err
		if batchErr == nil && network.Err() == nil {
			data, batchErr = readValues(client, oids)
		} else {
			batchErr = errRead
		}
		now := time.Now()
		for _, j := range batch {
			sample := reading{at: now, problem: errRead.Error()}
			if batchErr == nil {
				sample = j.sample(data, now)
			}
			if saveErr := s.save(ctx, j, sample); saveErr != nil {
				return saveErr
			}
		}
	}
	return nil
}

func (s sensorEngine) run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, 32)
	var cleanup time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if time.Now().After(cleanup) {
			res, err := s.db.ExecContext(ctx, `DELETE FROM snmp_samples WHERE ctid IN
    (SELECT ctid FROM snmp_samples WHERE measured_at<now()-interval '7 days' LIMIT 10000)`)
			cleanup = time.Now().Add(time.Hour)
			if err != nil {
				log.Printf("Messwerte aufräumen: %v", err)
			} else if n, _ := res.RowsAffected(); n == 10000 {
				cleanup = time.Now()
			}
		}
		free := cap(slots) - len(slots)
		if free == 0 {
			continue
		}
		rows, err := s.db.QueryContext(ctx, `SELECT device_id,`+sensorBatch+` FROM snmp_sensors
   WHERE NOT paused AND next_run<=now() AND busy_until<=now()
   GROUP BY 1,2 ORDER BY min(next_run) LIMIT $1`, free)
		if err != nil {
			log.Printf("Sensorplanung: %v", err)
			continue
		}
		for rows.Next() {
			var id int64
			var batchID int64
			if err := rows.Scan(&id, &batchID); err != nil {
				log.Printf("Sensorplanung: %v", err)
				break
			}
			slots <- struct{}{}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-slots }()
				if err := s.pollDevice(ctx, id, batchID); err != nil && ctx.Err() == nil {
					log.Printf("Sensoren für Gerät %d: %v", id, err)
				}
			}()
		}
		if rows.Err() != nil && ctx.Err() == nil {
			log.Printf("Sensorplanung: %v", rows.Err())
		}
		rows.Close()
	}
}
