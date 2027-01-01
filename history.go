package main

import (
	"net/http"
	"strconv"
)

type historyRange struct {
	age  string
	step int
}

var historyRanges = map[int]historyRange{
	1:     {"1 hour", 5},
	24:    {"24 hours", 300},
	168:   {"7 days", 1800},
	720:   {"30 days", 300},
	8760:  {"1 year", 3600},
	43800: {"5 years", 86400},
}

func (s sampleStore) historySQL() string {
	return `WITH bounds AS (
  SELECT $3::integer * interval '1 second' AS stride,
   ((now() AT TIME ZONE 'UTC') - $2::interval) AT TIME ZONE 'UTC' AS cutoff
 ), target AS (
  SELECT id,stride,CASE WHEN $5::boolean THEN date_bin(stride,cutoff,'epoch') ELSE cutoff END AS start_at
  FROM ` + s.name + `_sensors CROSS JOIN bounds
  WHERE device_id=$1 AND ($4::bigint IS NULL OR id=$4)
 ), raw AS (
  SELECT r.* FROM ` + s.name + `_samples r JOIN target t ON t.id=r.sensor_id
  WHERE r.measured_at>=t.start_at AND r.measured_at<=now()
 ), combined AS (
  ` + s.rawValues("raw") + ` WHERE value IS NOT NULL OR channel IN ('avg','incoming')
  UNION ALL
  SELECT sensor_id,bucket,channel,samples,total,minimum,maximum
  FROM ` + s.name + `_archive a JOIN target t ON t.id=a.sensor_id
  WHERE a.bucket>=t.start_at AND a.bucket<=now() AND a.resolution<=$3
 ), metrics AS (
  SELECT date_bin(stride,stamp,'epoch') AS bucket,channel,max(stamp) AS latest,
   sum(total)/nullif(sum(samples),0)::double precision AS mean,
   min(minimum) AS low,max(maximum) AS high,sum(samples) AS n
  FROM combined CROSS JOIN bounds GROUP BY 1,2
 ), grouped AS (
  SELECT bucket,jsonb_object_agg(channel,mean) || jsonb_build_object(
   'at',CASE WHEN $5 THEN bucket ELSE max(latest) END,
   'min',jsonb_object_agg(channel,low),'max',jsonb_object_agg(channel,high),
   'count',jsonb_object_agg(channel,n)) AS point
  FROM metrics GROUP BY bucket
 )
 SELECT json_build_object('now',now(),'from',(SELECT CASE WHEN $5 THEN date_bin(stride,cutoff,'epoch') ELSE cutoff END FROM bounds),
 'step',$3,'points',coalesce(json_agg(point ORDER BY bucket),'[]'::json)) FROM grouped`
}

func (s sensorEngine) history(w http.ResponseWriter, r *http.Request) {
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	period, ok := historyRanges[hours]
	if !ok {
		http.Error(w, "Ungültiger Zeitraum.", 400)
		return
	}
	store := pingStore
	var sensor any
	if raw := r.URL.Query().Get("sensor"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 {
			http.Error(w, "Ungültiger Sensor.", 400)
			return
		}
		sensor = id
		store = sensorStore
	}
	rowJSON(w, s.db.QueryRowContext(r.Context(), store.historySQL(), r.PathValue("id"), period.age, period.step, sensor, hours > 168))
}
