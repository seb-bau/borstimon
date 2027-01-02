package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

func (s sensorEngine) networkSensor(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind     string
		Config   networkConfig
		Interval int
	}
	if !decode(w, r, &body) {
		return
	}
	if err := body.Config.validate(body.Kind); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	ctx := r.Context()
	device := r.PathValue("id")
	if strings.HasSuffix(r.URL.Path, "/test") {
		var address string
		if err := s.db.QueryRowContext(ctx, "SELECT address FROM devices WHERE id=$1", device).Scan(&address); err != nil {
			fail(w, err)
			return
		}
		result := measureNetwork(ctx, address, body.Kind, body.Config)
		reply(w, map[string]any{"incoming": result.in, "problem": result.problem, "answer": result.answer})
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
		err = s.db.QueryRowContext(ctx, `UPDATE snmp_sensors SET network_config=$1,last_answer=NULL,interval_s=$2,
   generation=generation+1,next_run=now(),busy_until='-infinity'
   WHERE device_id=$3 AND id=$4 AND kind=$5 AND target=$6 RETURNING id`, string(raw), body.Interval, device, sensor, body.Kind, target).Scan(&id)
	} else {
		err = s.db.QueryRowContext(ctx, `INSERT INTO snmp_sensors(device_id,kind,target,label,interval_s,network_config)
   VALUES($1,$2,$3,$6,$4,$5) ON CONFLICT DO NOTHING RETURNING id`, device, body.Kind, target, body.Interval, string(raw), body.Config.label()).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Messziel bereits vorhanden oder geändert. Für ein anderes Ziel einen neuen Sensor anlegen.", 409)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, map[string]int64{"id": id})
}
