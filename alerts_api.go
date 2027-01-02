package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func (s sensorEngine) alertRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/alerts", s.alertOverview)
	mux.HandleFunc("PUT /api/alerts/channels", s.channelSettings)
	mux.HandleFunc("DELETE /api/alerts/channels", s.channelSettings)
	mux.HandleFunc("POST /api/alerts/channels/{channel}/test", s.channelTest)
	mux.HandleFunc("GET /api/alerts/incidents/{incident}", s.incident)
	mux.HandleFunc("POST /api/alerts/incidents/{incident}", s.incident)
	mux.HandleFunc("GET /api/alerts/schedules", s.schedules)
	mux.HandleFunc("PUT /api/alerts/schedules", s.schedules)
	mux.HandleFunc("DELETE /api/alerts/schedules", s.schedules)
	mux.HandleFunc("PUT /api/alerts/assignment", s.assignSchedule)
	mux.HandleFunc("PUT /api/alerts/rules", s.changeRule)
	mux.HandleFunc("DELETE /api/alerts/rules", s.changeRule)
	mux.HandleFunc("POST /api/alerts/windows", s.addWindow)
	mux.HandleFunc("DELETE /api/alerts/windows/{window}", s.endWindow)
	mux.HandleFunc("PUT /api/alerts/mail", s.mailOptions)
	mux.HandleFunc("POST /api/alerts/mail/test", s.mailOptions)
}

func (s sensorEngine) alertOverview(w http.ResponseWriter, r *http.Request) {
	rowJSON(w, s.db.QueryRowContext(r.Context(), `SELECT json_build_object(
 'mail',(SELECT config || jsonb_build_object('HasPassword',secret IS NOT NULL) FROM alert_mail),
 'channels',coalesce((SELECT json_agg(json_build_object('ID',id,'Name',name,'Kind',kind,'Enabled',enabled) ORDER BY name) FROM alert_channels),'[]'),
 'rules',coalesce((SELECT json_agg(config ORDER BY scope,metric) FROM alert_rules),'[]'),
 'windows',coalesce((SELECT json_agg(w ORDER BY starts) FROM alert_windows w WHERE ends>now()),'[]'),
 'active',coalesce((SELECT json_agg(json_build_object('level',a.level,'since',a.since,'device',d.id,
 'name',d.name,'group',d.group_name,'sensor',coalesce(s.label,'Ping'),'source',a.source,
 'stage',a.stage,'next',CASE WHEN a.acknowledged_at IS NULL THEN a.notice_at END,'incident',a.incident_id,'ackBy',a.acknowledged_by,'assignee',a.assignee,'metric',r.metric,'scope',r.scope,'reason',a.reason) ORDER BY a.acknowledged_at IS NULL DESC,a.level DESC,a.since DESC)`+activeAlarms+`),'[]'),
 'events',coalesce((SELECT json_agg(e ORDER BY e.id DESC) FROM
 (SELECT id,incident_id AS incident,channel_id,channel_name,notice,stage,happened,title,level,reason,delivery,error,attempts,next_try FROM alert_events ORDER BY id DESC LIMIT 100)e),'[]'))`))
}

func (s sensorEngine) validScope(ctx context.Context, scope string) bool {
	if scope == "*" {
		return true
	}
	if strings.ContainsRune(scope, 0) {
		return false
	}
	var ok bool
	return s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM devices WHERE $1='d:'||id OR $1='g:'||group_name)`, scope).Scan(&ok) == nil && ok
}

func (r alertRule) validate() error {
	if err := r.validateNotices(); err != nil {
		return err
	}
	unit, known := alertUnits[r.Metric]
	if !known {
		return errors.New("Unbekannte Messgröße.")
	}
	if r.Count < 1 || r.Count > 100 {
		return errors.New("Bitte 1 bis 100 Messungen wählen.")
	}
	if r.Recipients != "" {
		if _, err := mailAddresses(r.Recipients); err != nil {
			return err
		}
	}
	if r.Metric == "status" || !r.Enabled {
		return nil
	}
	if r.Warning == nil && r.Critical == nil {
		return errors.New("Mindestens eine Schwelle angeben.")
	}
	for _, v := range []*float64{r.Warning, r.Critical} {
		if v != nil && unit == "%" && (*v < 0 || *v > 100) {
			return errors.New("Prozentwerte müssen zwischen 0 und 100 liegen.")
		}
	}
	if r.Warning != nil && r.Critical != nil {
		if r.Below && *r.Warning <= *r.Critical || !r.Below && *r.Warning >= *r.Critical {
			return errors.New("Die kritische Schwelle muss weiter im Alarmbereich liegen als die Warnschwelle.")
		}
	}
	return nil
}

func (s sensorEngine) changeRule(w http.ResponseWriter, r *http.Request) {
	var rule alertRule
	if !decode(w, r, &rule) {
		return
	}
	ctx := r.Context()
	rule.ID = 0
	rule.Recipients = strings.TrimSpace(rule.Recipients)
	for i := range rule.Stages {
		rule.Stages[i].Recipients = strings.TrimSpace(rule.Stages[i].Recipients)
	}
	if !s.validScope(ctx, rule.Scope) {
		http.Error(w, "Gerät oder Gruppe fehlt.", 400)
		return
	}
	if r.Method == http.MethodPut {
		if err := rule.validate(); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
	}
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
	var changed sql.Result
	if r.Method == http.MethodDelete {
		changed, err = tx.ExecContext(ctx, "DELETE FROM alert_rules WHERE scope=$1 AND metric=$2", rule.Scope, rule.Metric)
	} else {
		ok, errCheck := rule.validChannels(ctx, tx)
		if errCheck != nil {
			fail(w, errCheck)
			return
		}
		if !ok {
			http.Error(w, "Ein ausgewählter Kanal fehlt. Bitte die Regel erneut öffnen.", 400)
			return
		}
		raw, _ := json.Marshal(rule)
		changed, err = tx.ExecContext(ctx, `INSERT INTO alert_rules(scope,metric,config) VALUES($1,$2,$3)
    ON CONFLICT(scope,metric) DO UPDATE SET config=excluded.config WHERE alert_rules.config IS DISTINCT FROM excluded.config`, rule.Scope, rule.Metric, string(raw))
	}
	if err != nil {
		fail(w, err)
		return
	}
	if n, _ := changed.RowsAffected(); n == 0 {
		w.WriteHeader(204)
		return
	}
	_, err = tx.ExecContext(ctx, `WITH cleared AS (DELETE FROM alert_states a USING alert_rules ar,devices d
 WHERE ar.id=a.rule_id AND ar.metric=$2 AND $1 IN ('*','g:'||d.group_name,'d:'||d.id)
 AND (ar.scope=$1 OR ar.scope='*' OR (starts_with($1,'d:') AND ar.scope='g:'||d.group_name))
 AND (a.sensor_id IN (SELECT id FROM snmp_sensors WHERE device_id=d.id)
  OR a.ping_id IN (SELECT id FROM ping_sensors WHERE device_id=d.id)) RETURNING a.source,a.rule_id)
 UPDATE alert_events e SET delivery='cancelled' WHERE e.delivery='pending' AND
 (EXISTS (SELECT 1 FROM cleared c WHERE c.source=e.source AND c.rule_id=e.rule_id)
  OR NOT EXISTS (SELECT 1 FROM alert_rules r WHERE r.id=e.rule_id))`, rule.Scope, rule.Metric)
	if err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s sensorEngine) addWindow(w http.ResponseWriter, r *http.Request) {
	var window struct {
		Scope, Title string
		Starts, Ends time.Time
	}
	if !decode(w, r, &window) {
		return
	}
	window.Title = strings.TrimSpace(window.Title)
	if !s.validScope(r.Context(), window.Scope) || window.Title == "" || strings.ContainsRune(window.Title, 0) || utf8.RuneCountInString(window.Title) > 120 || window.Starts.IsZero() || !window.Ends.After(window.Starts) || !window.Ends.After(time.Now()) {
		http.Error(w, "Bereich, Bezeichnung und Zeitraum prüfen. Das Ende muss in der Zukunft liegen.", 400)
		return
	}
	_, err := s.db.ExecContext(r.Context(), `INSERT INTO alert_windows(scope,title,starts,ends) VALUES($1,$2,$3,$4)`, window.Scope, window.Title, window.Starts, window.Ends)
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s sensorEngine) endWindow(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("window"), 10, 64)
	if err != nil || id < 1 {
		http.Error(w, "Ungültiges Wartungsfenster.", 400)
		return
	}
	_, err = s.db.ExecContext(r.Context(), `WITH cancelled AS (
 DELETE FROM alert_windows WHERE id=$1 AND starts>=now())
 UPDATE alert_windows SET ends=now() WHERE id=$1 AND starts<now() AND ends>now()`, id)
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (s sensorEngine) mailOptions(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		var body struct {
			Config   mailSettings
			Password string
		}
		if !decode(w, r, &body) {
			return
		}
		if err := s.saveMail(r.Context(), body.Config, body.Password); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
	} else {
		c, err := readMail(r.Context(), s.db)
		if err != nil {
			fail(w, err)
			return
		}
		n := notification{level: 3, happened: time.Now(), title: "SMTP-Test", reason: "Der E-Mail-Versand von BorstiMon funktioniert.", recipients: c.Recipients}
		if err = s.deliver(r.Context(), c, n, nil); err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
	}
	w.WriteHeader(204)
}
