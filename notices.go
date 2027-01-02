package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/lib/pq"
)

type escalation struct {
	Minutes    int
	Recipients string
	Channels   []int64
}

func (r alertRule) usesChannel(id int64) bool {
	if slices.Contains(r.Channels, id) {
		return true
	}
	for _, stage := range r.Stages {
		if slices.Contains(stage.Channels, id) {
			return true
		}
	}
	return false
}

func (r alertRule) validateNotices() error {
	if r.Reminder < 0 || r.Reminder > 10080 || len(r.Stages) > 3 {
		return errors.New("Höchstens drei Stufen und ein Erinnerungsintervall von 0 bis 10.080 Minuten wählen.")
	}
	previous := 0
	for _, stage := range r.Stages {
		if stage.Minutes <= previous || stage.Minutes > 10080 || stage.Recipients == "" && len(stage.Channels) == 0 {
			return errors.New("Eskalationszeiten aufsteigend von 1 bis 10.080 Minuten und mindestens ein Ziel pro Stufe wählen.")
		}
		previous = stage.Minutes
		if stage.Recipients != "" {
			if _, err := mailAddresses(stage.Recipients); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r alertRule) validChannels(ctx context.Context, tx *sql.Tx) (bool, error) {
	ids := slices.Clone(r.Channels)
	for _, stage := range r.Stages {
		ids = append(ids, stage.Channels...)
	}
	if len(ids) == 0 {
		return true, nil
	}
	var valid bool
	err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM unnest($1::bigint[]) AS channel(id)
 WHERE NOT EXISTS(SELECT 1 FROM alert_channels c WHERE c.id=channel.id))`, pq.Array(ids)).Scan(&valid)
	return valid, err
}

type noticeEvent struct {
	incident, source, device    int64
	since, happened             time.Time
	title, reason, kind         string
	level, stage, previousStage int
	acknowledged                bool
}

func (r alertRule) nextNotice(n noticeEvent) any {
	var next time.Time
	if r.Reminder > 0 && (!r.NoMail || len(r.Channels) > 0 || n.stage > 0) {
		next = n.happened.Add(time.Duration(r.Reminder) * time.Minute)
	}
	if n.stage < len(r.Stages) {
		due := n.since.Add(time.Duration(r.Stages[n.stage].Minutes) * time.Minute)
		if next.IsZero() || due.Before(next) {
			next = due
		}
	}
	if next.IsZero() {
		return nil
	}
	return next
}

func (r alertRule) enqueue(ctx context.Context, tx *sql.Tx, n noticeEvent, mail mailSettings) error {
	if n.stage < 0 || n.stage > len(r.Stages) || n.previousStage < 0 || n.previousStage > n.stage {
		return errors.New("Ungültige Eskalationsstufe.")
	}
	if n.kind == "change" {
		if _, err := tx.ExecContext(ctx, `UPDATE alert_events SET delivery='cancelled' WHERE incident_id=$1 AND level>0 AND delivery='pending'`, n.incident); err != nil {
			return err
		}
	}
	if n.level > 0 && (r.Reminder > 0 || len(r.Stages) > 0) {
		if _, err := tx.ExecContext(ctx, "UPDATE alert_states SET stage=$2,notice_at=$3 WHERE incident_id=$1", n.incident, n.stage, r.nextNotice(n)); err != nil {
			return err
		}
	}
	ids := slices.Clone(r.Channels)
	recipients := r.Recipients
	if recipients == "" {
		recipients = mail.Recipients
	}
	if r.NoMail {
		recipients = ""
	}
	for _, stage := range r.Stages[:n.stage] {
		ids = append(ids, stage.Channels...)
		if stage.Recipients != "" {
			recipients += "," + stage.Recipients
		}
	}
	if n.kind == "escalation" {
		ids = nil
		recipients = ""
		for _, target := range r.Stages[n.previousStage:n.stage] {
			ids = append(ids, target.Channels...)
			if target.Recipients != "" {
				recipients += "," + target.Recipients
			}
		}
	}
	allowed := n.level > 0 || r.Recovery
	insertMail := func(addresses string) error {
		status := "off"
		if addresses != "" && mail.Enabled && allowed {
			status = "pending"
			if n.acknowledged && n.level > 0 {
				status = "cancelled"
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO alert_events(happened,device_id,source,rule_id,title,reason,level,recipients,delivery,incident_id,channel_id,channel_name,notice,stage)
 SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,0,'E-Mail',$11,$12
 WHERE $11::text<>'reminder' OR NOT EXISTS(SELECT 1 FROM alert_events
 WHERE incident_id=$10 AND channel_id=0 AND recipients=$8 AND delivery='pending' AND notice='reminder')`, n.happened, n.device, n.source, r.ID, n.title, n.reason, n.level, addresses, status, n.incident, n.kind, n.stage)
		return err
	}
	var addresses []string
	for _, part := range strings.Split(recipients, ",") {
		address := strings.TrimSpace(part)
		if address != "" && !slices.Contains(addresses, address) {
			addresses = append(addresses, address)
		}
	}
	if len(addresses) == 0 && len(ids) == 0 {
		return insertMail("")
	}
	for batch := range slices.Chunk(addresses, 20) {
		if err := insertMail(strings.Join(batch, ", ")); err != nil {
			return err
		}
	}
	if len(ids) > 0 {
		_, err := tx.ExecContext(ctx, `INSERT INTO alert_events(happened,device_id,source,rule_id,title,reason,level,recipients,delivery,incident_id,channel_id,channel_name,notice,stage)
 SELECT $1,$2,$3,$4,$5,$6,$7,'',CASE WHEN NOT enabled OR NOT $8 THEN 'off' WHEN $9 THEN 'cancelled' ELSE 'pending' END,$10,id,name,$11,$12
 FROM alert_channels c WHERE id=ANY($13::bigint[]) AND ($11::text<>'reminder' OR NOT EXISTS(
 SELECT 1 FROM alert_events WHERE incident_id=$10 AND channel_id=c.id AND delivery='pending' AND notice='reminder')) ORDER BY id`, n.happened, n.device, n.source, r.ID, n.title, n.reason, n.level, allowed, n.acknowledged && n.level > 0, n.incident, n.kind, n.stage, pq.Array(ids))
		return err
	}
	return nil
}

func (s sensorEngine) dueNotices(ctx context.Context, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(72450311)"); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.incident_id,a.source,d.id,a.since,a.level,a.stage,a.reason,
 d.group_name,d.name,coalesce(s.label,'Ping'),r.id,r.config`+activeAlarms+`
 AND a.acknowledged_at IS NULL AND a.notice_at<=$1
 AND NOT EXISTS(SELECT 1 FROM alert_windows w WHERE w.scope IN ('*','g:'||d.group_name,'d:'||d.id)
 AND w.starts<=$1 AND w.ends>$1)
 ORDER BY a.notice_at,a.incident_id LIMIT 128 FOR UPDATE OF a SKIP LOCKED`, now)
	if err != nil {
		return err
	}
	defer rows.Close()
	type due struct {
		noticeEvent
		rule alertRule
	}
	var batch []due
	for rows.Next() {
		var item due
		var p alertPoint
		var raw []byte
		if err := rows.Scan(&item.incident, &item.source, &item.device, &item.since, &item.level, &item.stage, &item.reason, &p.group, &p.name, &p.label, &item.rule.ID, &raw); err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &item.rule); err != nil {
			return err
		}
		item.title = p.title(item.rule.Metric)
		item.happened = now
		batch = append(batch, item)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(batch) == 0 {
		return tx.Commit()
	}
	mail, err := readMail(ctx, tx)
	if err != nil {
		return err
	}
	for _, item := range batch {
		item.kind = "reminder"
		item.previousStage = item.stage
		for item.stage < len(item.rule.Stages) && !item.since.Add(time.Duration(item.rule.Stages[item.stage].Minutes)*time.Minute).After(now) {
			item.stage++
			item.kind = "escalation"
		}
		if err = item.rule.enqueue(ctx, tx, item.noticeEvent, mail); err != nil {
			return err
		}
	}
	return tx.Commit()
}
