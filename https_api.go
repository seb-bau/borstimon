package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

func (s sensorEngine) webSensor(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind     string
		Config   webConfig
		Interval int
	}
	if !decode(w, r, &body) {
		return
	}
	ctx := r.Context()
	device := r.PathValue("id")
	var address string
	if err := s.db.QueryRowContext(ctx, "SELECT address FROM devices WHERE id=$1", device).Scan(&address); err != nil {
		fail(w, err)
		return
	}
	if err := body.Config.validate(body.Kind, address); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/test") {
		sample := measureWeb(ctx, address, body.Kind, body.Config, nil)
		reply(w, map[string]any{"incoming": sample.in, "problem": sample.problem, "webResult": sample.web})
		return
	}
	if !validInterval(body.Interval) {
		http.Error(w, "Ungültiges Intervall.", 400)
		return
	}
	raw, err := json.Marshal(body.Config)
	if err != nil {
		fail(w, err)
		return
	}
	target := body.Config.target()
	var id int64
	if r.Method == http.MethodPut {
		sensor, parseErr := strconv.ParseInt(r.PathValue("sensor"), 10, 64)
		if parseErr != nil || sensor < 1 {
			http.Error(w, "Ungültiger Sensor.", 400)
			return
		}
		err = s.db.QueryRowContext(ctx, `UPDATE snmp_sensors SET web_config=$1,web_result=NULL,interval_s=$2,
   generation=generation+1,next_run=now(),busy_until='-infinity'
   WHERE device_id=$3 AND id=$4 AND kind=$5 AND target=$6 RETURNING id`, string(raw), body.Interval, device, sensor, body.Kind, target).Scan(&id)
	} else {
		err = s.db.QueryRowContext(ctx, `INSERT INTO snmp_sensors(device_id,kind,target,label,interval_s,web_config)
   VALUES($1,$2,$3,$3,$4,$5) ON CONFLICT DO NOTHING RETURNING id`, device, body.Kind, target, body.Interval, string(raw)).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "Für dieses Ziel gibt es bereits einen solchen HTTPS-Sensor.", 409)
			return
		}
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]int64{"id": id})
}

func (s sensorEngine) pollWeb(ctx context.Context, id int64, job sensorJob) error {
	var address string
	if err := s.db.QueryRowContext(ctx, "SELECT address FROM devices WHERE id=$1", id).Scan(&address); err != nil {
		return err
	}
	return s.save(ctx, job, measureWeb(ctx, address, job.kind, job.web, nil))
}
