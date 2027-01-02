package main

const reportSchema = `
CREATE TABLE IF NOT EXISTS availability_spans(
 ping_id bigint REFERENCES ping_sensors ON DELETE CASCADE,
 sensor_id bigint REFERENCES snmp_sensors ON DELETE CASCADE,
 source bigint GENERATED ALWAYS AS (coalesce(sensor_id,-ping_id)) STORED,
 starts timestamptz NOT NULL,
 ends timestamptz NOT NULL CHECK(ends>starts),
 state text NOT NULL CHECK(state IN ('up','down','maintenance')),
 PRIMARY KEY(source,starts), CHECK(num_nonnulls(ping_id,sensor_id)=1)
);
CREATE INDEX IF NOT EXISTS availability_end ON availability_spans(ends);
CREATE INDEX IF NOT EXISTS availability_ping ON availability_spans(ping_id) WHERE ping_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS availability_sensor ON availability_spans(sensor_id) WHERE sensor_id IS NOT NULL;

CREATE OR REPLACE FUNCTION record_availability() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 ping bigint;
 sensor bigint;
 device bigint;
 origin bigint;
 duration integer;
 plan bigint;
 boundary timestamptz;
 maintenance_end timestamptz;
 maintenance_start timestamptz;
 category text;
 current_state text := 'up';
 previous availability_spans%ROWTYPE;
 finish timestamptz;
BEGIN
 IF TG_TABLE_NAME='ping_samples' THEN
  ping := NEW.sensor_id;
  SELECT device_id,interval_s,schedule_id INTO device,duration,plan FROM ping_sensors WHERE id=ping;
  IF NEW.problem<>'' OR NEW.loss=100 THEN current_state := 'down';
  ELSIF NEW.loss IS NULL AND NEW.avg_ms IS NULL THEN RETURN NEW;
  END IF;
 ELSE
  sensor := NEW.sensor_id;
  SELECT device_id,interval_s,kind,schedule_id INTO device,duration,category,plan FROM snmp_sensors WHERE id=sensor;
  IF NEW.problem<>'' OR (category='traffic' AND NEW.status=2)
   OR (category='ssh_service' AND NEW.status IS DISTINCT FROM 1) THEN current_state := 'down';
  ELSIF NEW.incoming IS NULL AND NEW.status IS NULL THEN RETURN NEW;
  END IF;
 END IF;
 origin := coalesce(sensor,-ping);
 finish := NEW.measured_at + duration * interval '1 second';
 IF plan IS NOT NULL THEN
  IF NOT schedule_active(plan,NEW.measured_at) THEN RETURN NEW; END IF;
  boundary := date_trunc('minute',NEW.measured_at)+interval '1 minute';
  WHILE boundary<finish LOOP
   IF NOT schedule_active(plan,boundary) THEN finish:=boundary; EXIT; END IF;
   boundary:=boundary+interval '1 minute';
  END LOOP;
 END IF;
 SELECT max(w.ends) FILTER (WHERE w.starts<=NEW.measured_at),
   min(w.starts) FILTER (WHERE w.starts>NEW.measured_at)
 INTO maintenance_end,maintenance_start FROM alert_windows w JOIN devices d ON d.id=device
 WHERE w.scope IN ('*','d:'||d.id,'g:'||d.group_name)
 AND w.ends>NEW.measured_at AND w.starts<finish;
 IF maintenance_end IS NOT NULL THEN
  current_state := 'maintenance';
  finish:=least(finish,maintenance_end);
 ELSIF maintenance_start IS NOT NULL THEN
  finish:=maintenance_start;
 END IF;
 SELECT * INTO previous FROM availability_spans WHERE source=origin ORDER BY starts DESC LIMIT 1 FOR UPDATE;
 IF FOUND THEN
  IF NEW.measured_at<=previous.starts THEN RETURN NEW; END IF;
  IF NEW.measured_at<=previous.ends+interval '2 seconds' THEN
   IF previous.state=current_state THEN
    UPDATE availability_spans SET ends=finish WHERE source=origin AND starts=previous.starts;
    RETURN NEW;
   END IF;
   UPDATE availability_spans SET ends=NEW.measured_at WHERE source=origin AND starts=previous.starts;
  END IF;
 END IF;
 INSERT INTO availability_spans(ping_id,sensor_id,starts,ends,state)
 VALUES(ping,sensor,NEW.measured_at,finish,current_state);
 RETURN NEW;
END $$;
CREATE OR REPLACE FUNCTION stop_availability() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 origin bigint;
 stopped timestamptz:=clock_timestamp();
BEGIN
 origin:=CASE WHEN TG_TABLE_NAME='ping_sensors' THEN -NEW.id ELSE NEW.id END;
 UPDATE availability_spans SET ends=stopped WHERE source=origin AND starts<stopped AND ends>stopped;
 RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER pause_ping AFTER UPDATE OF paused,schedule_id ON ping_sensors
 FOR EACH ROW WHEN (NEW.paused OR NEW.schedule_id IS DISTINCT FROM OLD.schedule_id) EXECUTE FUNCTION stop_availability();
CREATE OR REPLACE TRIGGER pause_sensor AFTER UPDATE OF paused,schedule_id ON snmp_sensors
 FOR EACH ROW WHEN (NEW.paused OR NEW.schedule_id IS DISTINCT FROM OLD.schedule_id) EXECUTE FUNCTION stop_availability();
CREATE OR REPLACE TRIGGER ping_availability AFTER INSERT ON ping_samples FOR EACH ROW EXECUTE FUNCTION record_availability();
CREATE OR REPLACE TRIGGER sensor_availability AFTER INSERT ON snmp_samples FOR EACH ROW EXECUTE FUNCTION record_availability();
` + reportPlanSchema

const availabilityQuery = `WITH inventory AS (
 SELECT -p.id AS source,p.device_id,'Ping' AS label FROM ping_sensors p
 UNION ALL SELECT s.id,s.device_id,CASE s.kind WHEN 'certificate' THEN 'Zertifikat · '
 WHEN 'content' THEN 'HTTPS · ' WHEN 'traffic' THEN 'Traffic · ' ELSE '' END || s.label FROM snmp_sensors s
), selected AS (
 SELECT i.source,d.id,d.group_name,d.name,i.label FROM inventory i JOIN devices d ON d.id=i.device_id
 WHERE $3 IN ('*','g:'||d.group_name,'d:'||d.id,'s:'||i.source)
), spans AS (
 SELECT a.source,a.state,greatest(a.starts,$1) AS first_at,least(a.ends,$2) AS last_at,
  extract(epoch FROM least(a.ends,$2)-greatest(a.starts,$1)) AS seconds
 FROM availability_spans a WHERE a.starts<$2 AND a.ends>$1
)
SELECT i.source,i.id,i.group_name,i.name,i.label,
 coalesce(sum(seconds) FILTER (WHERE state='up'),0),
 coalesce(sum(seconds) FILTER (WHERE state='down'),0),
 coalesce(sum(seconds) FILTER (WHERE state='maintenance'),0),
 count(*) FILTER (WHERE state='down'),
 coalesce(max(seconds) FILTER (WHERE state='down'),0),
 max(first_at) FILTER (WHERE state='down'),max(last_at) FILTER (WHERE state='down')
 FROM selected i LEFT JOIN spans a USING(source)
 GROUP BY i.source,i.id,i.group_name,i.name,i.label
 ORDER BY i.group_name,i.name,i.id,i.label,i.source`
