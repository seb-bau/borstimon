package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
)

const alertSchema = `
CREATE TABLE IF NOT EXISTS alert_mail(
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 config jsonb NOT NULL, secret bytea
);
CREATE TABLE IF NOT EXISTS alert_rules(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 scope text NOT NULL, metric text NOT NULL, config jsonb NOT NULL,
 UNIQUE(scope,metric)
);
WITH first_install AS (
 INSERT INTO alert_mail(config) VALUES('{"Enabled":false,"Mode":"starttls","Port":587}')
 ON CONFLICT DO NOTHING RETURNING singleton)
INSERT INTO alert_rules(scope,metric,config)
 SELECT '*','status','{"Scope":"*","Metric":"status","Enabled":true,"Count":1,"Recovery":true}' FROM first_install
 ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS alert_windows(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, scope text NOT NULL,
 title text NOT NULL, starts timestamptz NOT NULL, ends timestamptz NOT NULL CHECK(ends>starts)
);
CREATE INDEX IF NOT EXISTS alert_window_scope ON alert_windows(scope,ends);
CREATE TABLE IF NOT EXISTS alert_inputs(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 ping_id bigint REFERENCES ping_sensors ON DELETE CASCADE,
 sensor_id bigint REFERENCES snmp_sensors ON DELETE CASCADE,
 measured timestamptz NOT NULL, value double precision, secondary double precision,
 status integer, problem text NOT NULL, warning boolean NOT NULL DEFAULT false,
 CHECK(num_nonnulls(ping_id,sensor_id)=1)
);
CREATE TABLE IF NOT EXISTS alert_states(
 ping_id bigint REFERENCES ping_sensors ON DELETE CASCADE,
 sensor_id bigint REFERENCES snmp_sensors ON DELETE CASCADE,
 source bigint GENERATED ALWAYS AS (coalesce(sensor_id,-ping_id)) STORED,
 rule_id bigint REFERENCES alert_rules ON DELETE CASCADE,
 level integer NOT NULL, streak integer NOT NULL, reason text NOT NULL, since timestamptz NOT NULL,
 PRIMARY KEY(source,rule_id), CHECK(num_nonnulls(ping_id,sensor_id)=1)
);
CREATE TABLE IF NOT EXISTS alert_events(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, happened timestamptz NOT NULL,
 device_id bigint NOT NULL, source bigint NOT NULL, rule_id bigint NOT NULL,
 title text NOT NULL, reason text NOT NULL, level integer NOT NULL, recipients text NOT NULL,
 delivery text NOT NULL, attempts integer NOT NULL DEFAULT 0, next_try timestamptz NOT NULL DEFAULT now(),
 error text NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS alert_pending ON alert_events(next_try) WHERE delivery='pending';
CREATE INDEX IF NOT EXISTS alert_transitions ON alert_events(source,rule_id,id);
CREATE INDEX IF NOT EXISTS alert_expiry ON alert_events(happened);
`

type alertRule struct {
	ID                       int64 `json:"-"`
	Scope, Metric            string
	Enabled, Recovery, Below bool
	Warning, Critical        *float64
	Count                    int
	Recipients               string
	NoMail                   bool         `json:",omitempty"`
	Channels                 []int64      `json:",omitempty"`
	Reminder                 int          `json:",omitempty"`
	Stages                   []escalation `json:",omitempty"`
}

type alertPoint struct {
	source, device                    int64
	group, name, kind, label, problem string
	measured                          time.Time
	value, secondary                  *float64
	status                            int
	warning, paused, maintenance      bool
}

type alertState struct {
	Level, Streak int
	Reason        string
}

var alertUnits = map[string]string{
	"status": "", "latency": "ms", "loss": "%", "cpu": "%", "ram": "%", "disk": "%",
	"tcp": "ms", "dns": "ms", "content": "ms", "certificate": "Tage", "uptime": "s", "oid": "", "incoming": "Mbit/s", "outgoing": "Mbit/s",
}

func (p alertPoint) metrics() map[string]*float64 {
	m := map[string]*float64{"status": nil}
	switch p.kind {
	case "ping":
		m["latency"], m["loss"] = p.value, p.secondary
	case "traffic":
		for name, value := range map[string]*float64{"incoming": p.value, "outgoing": p.secondary} {
			if value != nil {
				mbps := *value / 1e6
				m[name] = &mbps
			}
		}
	default:
		m[strings.TrimPrefix(p.kind, "ssh_")] = p.value
	}
	return m
}

func (p alertPoint) statusLevel() (int, string) {
	switch {
	case p.problem != "":
		return 2, p.problem
	case p.kind == "ssh_service" && p.status != 1:
		return 2, "systemd-Dienst nicht aktiv"
	case p.kind == "traffic" && p.status == 2:
		return 2, "Schnittstelle inaktiv"
	case p.kind == "ping" && p.secondary != nil && *p.secondary > 0:
		return 1, fmt.Sprintf("Paketverlust %.1f %%", *p.secondary)
	case p.warning:
		return 1, "Zertifikat läuft bald ab"
	case p.value == nil:
		return -1, ""
	default:
		return 0, "Sensor wieder in Ordnung"
	}
}

func (r alertRule) evaluate(p alertPoint, value *float64) (int, string) {
	if r.Metric == "status" {
		return p.statusLevel()
	}
	if value == nil {
		return -1, ""
	}
	op := "≥"
	if r.Below {
		op = "≤"
	}
	unit := alertUnits[r.Metric]
	for i, limit := range []*float64{r.Critical, r.Warning} {
		if limit != nil && (r.Below && *value <= *limit || !r.Below && *value >= *limit) {
			return 2 - i, fmt.Sprintf("%.6g %s %s %.6g %s", *value, unit, op, *limit, unit)
		}
	}
	return 0, fmt.Sprintf("Wieder im Normalbereich (%.6g %s)", *value, unit)
}

func (r alertRule) advance(prev alertState, level int, reason string) alertState {
	if level < 0 {
		if prev.Level == 0 {
			return alertState{}
		}
		return prev
	}
	if level == 0 {
		return alertState{}
	}
	streak := min(prev.Streak+1, r.Count)
	if prev.Level == 0 && streak < r.Count {
		return alertState{Streak: streak}
	}
	return alertState{Level: level, Streak: r.Count, Reason: reason}
}

type ruleSet map[[2]string]alertRule

func (rules ruleSet) effective(p alertPoint, metric string) alertRule {
	for _, scope := range []string{fmt.Sprintf("d:%d", p.device), "g:" + p.group, "*"} {
		if rule, ok := rules[[2]string{scope, metric}]; ok {
			return rule
		}
	}
	return alertRule{}
}

func loadRules(ctx context.Context, tx *sql.Tx) (ruleSet, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,config FROM alert_rules")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rules := ruleSet{}
	for rows.Next() {
		var raw []byte
		var id int64
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var r alertRule
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		r.ID = id
		rules[[2]string{r.Scope, r.Metric}] = r
	}
	return rules, rows.Err()
}

const takeAlerts = `WITH deps AS MATERIALIZED (SELECT * FROM dependency_status), picked AS (
 SELECT i.id FROM alert_inputs i
 LEFT JOIN ping_sensors parent_ping ON parent_ping.id=i.ping_id
 LEFT JOIN snmp_sensors parent_sensor ON parent_sensor.id=i.sensor_id
 LEFT JOIN deps ds ON ds.device_id=coalesce(parent_ping.device_id,parent_sensor.device_id)
 WHERE ds.blocker IS NOT NULL OR ds.verified IS NULL OR ds.verified>=i.measured
 ORDER BY i.id LIMIT 256 FOR UPDATE OF i
), batch AS (
 DELETE FROM alert_inputs i USING picked WHERE picked.id=i.id RETURNING i.*
)
SELECT coalesce(b.sensor_id,-b.ping_id),d.id,d.group_name,d.name,coalesce(s.kind,'ping'),coalesce(s.label,'Ping'),
 b.measured,b.value,b.secondary,coalesce(b.status,0),b.problem,b.warning,coalesce(s.paused,p.paused)
 OR NOT schedule_active(coalesce(s.schedule_id,p.schedule_id),now())
 OR NOT schedule_active(coalesce(s.schedule_id,p.schedule_id),b.measured),
 d.id IN (SELECT device_id FROM deps WHERE blocker IS NOT NULL) OR
 EXISTS(SELECT 1 FROM alert_windows w WHERE w.scope IN ('*','g:'||d.group_name,'d:'||d.id)
 AND ((b.measured>=w.starts AND b.measured<w.ends) OR (now()>=w.starts AND now()<w.ends))),
 coalesce((SELECT json_object_agg(a.rule_id,json_build_object('Level',a.level,'Streak',a.streak,'Reason',a.reason))
 FROM alert_states a WHERE a.source=coalesce(b.sensor_id,-b.ping_id)),'{}')
 FROM batch b LEFT JOIN ping_sensors p ON p.id=b.ping_id LEFT JOIN snmp_sensors s ON s.id=b.sensor_id
 JOIN devices d ON d.id=coalesce(p.device_id,s.device_id) ORDER BY b.id`

func (p alertPoint) title(metric string) string {
	labels := map[string]string{"status": "Status", "cpu": "CPU", "ram": "RAM", "disk": "Festplatte", "latency": "Antwortzeit", "loss": "Paketverlust", "tcp": "TCP-Verbindungszeit", "dns": "DNS-Antwortzeit", "content": "HTTPS-Antwortzeit", "certificate": "Restlaufzeit", "incoming": "Empfang", "outgoing": "Versand", "oid": "OID", "uptime": "Betriebszeit"}
	return fmt.Sprintf("%s / %s · %s · %s", p.group, p.name, p.label, labels[metric])
}

func (p alertPoint) apply(ctx context.Context, tx *sql.Tx, rules ruleSet, states map[int64]alertState, mail mailSettings) error {
	if p.paused || p.maintenance {
		for id, state := range states {
			if state.Level == 0 && state.Streak > 0 {
				if _, err := tx.ExecContext(ctx, "DELETE FROM alert_states WHERE source=$1 AND rule_id=$2", p.source, id); err != nil {
					return err
				}
				delete(states, id)
			}
		}
		return nil
	}
	for metric, value := range p.metrics() {
		rule := rules.effective(p, metric)
		if !rule.Enabled {
			continue
		}
		prev := states[rule.ID]
		level, reason := rule.evaluate(p, value)
		next := rule.advance(prev, level, reason)
		if next == prev {
			continue
		}
		event := noticeEvent{kind: "change", source: p.source, device: p.device, happened: p.measured, title: p.title(metric), reason: reason, level: level}
		if next == (alertState{}) {
			if err := tx.QueryRowContext(ctx, "DELETE FROM alert_states WHERE source=$1 AND rule_id=$2 RETURNING incident_id,since,stage", p.source, rule.ID).Scan(&event.incident, &event.since, &event.stage); err != nil {
				return err
			}
		} else {
			err := tx.QueryRowContext(ctx, `INSERT INTO alert_states(ping_id,sensor_id,rule_id,level,streak,reason,since)
    VALUES(CASE WHEN $1::bigint<0 THEN -$1 END,CASE WHEN $1>0 THEN $1 END,$2,$3,$4,$5,$6)
    ON CONFLICT(source,rule_id) DO UPDATE SET level=excluded.level,streak=excluded.streak,reason=excluded.reason,
    acknowledged_at=CASE WHEN excluded.level<=alert_states.level THEN alert_states.acknowledged_at END,
    acknowledged_by=CASE WHEN excluded.level<=alert_states.level THEN alert_states.acknowledged_by END,
    since=CASE WHEN alert_states.level=0 THEN excluded.since ELSE alert_states.since END
    RETURNING incident_id,since,stage,acknowledged_at IS NOT NULL`, p.source, rule.ID, next.Level, next.Streak, next.Reason, p.measured).Scan(&event.incident, &event.since, &event.stage, &event.acknowledged)
			if err != nil {
				return err
			}
		}
		states[rule.ID] = next
		if next.Level == prev.Level {
			continue
		}
		if prev.Level > 0 && next.Level > prev.Level {
			if _, err := tx.ExecContext(ctx, `INSERT INTO incident_notes(incident_id,author,action) VALUES($1,'','escalate')`, event.incident); err != nil {
				return err
			}
		}
		if err := rule.enqueue(ctx, tx, event, mail); err != nil {
			return err
		}
	}
	return nil
}

func (s sensorEngine) evaluateAlerts(ctx context.Context) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(72450311)"); err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, takeAlerts)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var points []alertPoint
	states := map[int64]map[int64]alertState{}
	for rows.Next() {
		var p alertPoint
		var raw []byte
		if err = rows.Scan(&p.source, &p.device, &p.group, &p.name, &p.kind, &p.label, &p.measured, &p.value, &p.secondary, &p.status, &p.problem, &p.warning, &p.paused, &p.maintenance, &raw); err != nil {
			return 0, err
		}
		if states[p.source] == nil {
			m := map[int64]alertState{}
			if err = json.Unmarshal(raw, &m); err != nil {
				return 0, err
			}
			states[p.source] = m
		}
		points = append(points, p)
	}
	if rows.Err() != nil {
		return 0, rows.Err()
	}
	if len(points) == 0 {
		return 0, tx.Commit()
	}
	rules, err := loadRules(ctx, tx)
	if err != nil {
		return 0, err
	}
	mail, err := readMail(ctx, tx)
	if err != nil {
		return 0, err
	}
	for _, p := range points {
		if err = p.apply(ctx, tx, rules, states[p.source], mail); err != nil {
			return 0, err
		}
	}
	return len(points), tx.Commit()
}

func (s sensorEngine) runAlerts(ctx context.Context, health *activity) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var cleanup time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if time.Now().After(cleanup) {
			_, err := s.db.ExecContext(ctx, `DELETE FROM alert_events WHERE happened<now()-interval '30 days';
    DELETE FROM incident_notes n WHERE NOT EXISTS(SELECT 1 FROM alert_states WHERE incident_id=n.incident_id)
      AND NOT EXISTS(SELECT 1 FROM alert_events WHERE incident_id=n.incident_id);
    DELETE FROM alert_windows WHERE ends<now()-interval '30 days'`)
			if err != nil {
				log.Printf("Alarmprotokoll: %v", err)
			}
			cleanup = time.Now().Add(time.Hour)
		}
		for ctx.Err() == nil {
			n, err := s.evaluateAlerts(ctx)
			health.beat(err)
			if err != nil {
				log.Printf("Alarmauswertung: %v", err)
				break
			}
			if n < 256 {
				if err := s.dueNotices(ctx, time.Now()); err != nil && ctx.Err() == nil {
					health.beat(err)
					log.Printf("Erinnerungen: %v", err)
				}
				break
			}
		}
	}
}
