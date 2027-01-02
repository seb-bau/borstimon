package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

const incidentSchema = `
ALTER TABLE alert_states
 ADD COLUMN IF NOT EXISTS incident_id bigint GENERATED ALWAYS AS IDENTITY,
 ADD COLUMN IF NOT EXISTS acknowledged_by text,
 ADD COLUMN IF NOT EXISTS acknowledged_at timestamptz,
 ADD COLUMN IF NOT EXISTS assignee text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS current_incident ON alert_states(incident_id);
ALTER TABLE alert_events ADD COLUMN IF NOT EXISTS incident_id bigint;
CREATE INDEX IF NOT EXISTS incident_events ON alert_events(incident_id,id);
UPDATE alert_events e SET incident_id=a.incident_id FROM alert_states a
 WHERE e.incident_id IS NULL AND e.source=a.source AND e.rule_id=a.rule_id
 AND e.happened>=a.since AND e.level>0 AND a.level>0;
CREATE TABLE IF NOT EXISTS incident_notes(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 incident_id bigint NOT NULL, created timestamptz NOT NULL DEFAULT clock_timestamp(),
 author text NOT NULL, action text NOT NULL, comment text NOT NULL DEFAULT '', assignee text NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS incident_history ON incident_notes(incident_id,id);
`

type actorKey struct{}

func (s sensorEngine) incident(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("incident"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Ungültige Alarmnummer.", 400)
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		rowJSON(w, s.db.QueryRowContext(ctx, `SELECT json_build_object(
 'title',(SELECT title FROM alert_events WHERE incident_id=$1 ORDER BY id DESC LIMIT 1),
 'current',(SELECT json_build_object('level',level,'reason',reason,'since',since,'ackBy',acknowledged_by,
 'ackAt',acknowledged_at,'assignee',assignee) FROM alert_states WHERE incident_id=$1 AND level>0),
 'admins',(SELECT json_agg(username ORDER BY username) FROM accounts WHERE admin),
 'notes',coalesce((SELECT json_agg(n ORDER BY id DESC) FROM incident_notes n WHERE incident_id=$1),'[]'))
 WHERE EXISTS(SELECT 1 FROM alert_states WHERE incident_id=$1 AND level>0)
 OR EXISTS(SELECT 1 FROM alert_events WHERE incident_id=$1)`, id))
		return
	}
	var input struct {
		Action, Comment, Assignee string
		Level                     int
	}
	if !decode(w, r, &input) {
		return
	}
	input.Comment = strings.TrimSpace(input.Comment)
	if utf8.RuneCountInString(input.Comment) > 1000 || strings.ContainsRune(input.Comment, 0) || input.Action == "comment" && input.Comment == "" {
		http.Error(w, "Bitte einen Kommentar mit 1 bis 1.000 Zeichen eingeben.", 400)
		return
	}
	actor, ok := ctx.Value(actorKey{}).(string)
	if !ok || actor == "" {
		http.Error(w, "Anmeldung erforderlich.", 403)
		return
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback()
	var acknowledged bool
	var assignee string
	err = tx.QueryRowContext(ctx, `SELECT acknowledged_at IS NOT NULL,assignee FROM alert_states
 WHERE incident_id=$1 AND level=$2 AND level>0 FOR UPDATE`, id, input.Level).Scan(&acknowledged, &assignee)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (input.Action == "acknowledge" && acknowledged || input.Action == "reopen" && !acknowledged) {
		http.Error(w, "Der Alarm hat sich geändert. Bitte neu öffnen.", 409)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	switch input.Action {
	case "acknowledge":
		_, err = tx.ExecContext(ctx, `UPDATE alert_states SET acknowledged_by=$2,acknowledged_at=clock_timestamp() WHERE incident_id=$1`, id, actor)
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE alert_events SET delivery='cancelled' WHERE incident_id=$1 AND level>0 AND delivery='pending'`, id)
		}
	case "reopen":
		_, err = tx.ExecContext(ctx, "UPDATE alert_states SET acknowledged_by=NULL,acknowledged_at=NULL WHERE incident_id=$1", id)
	case "assign":
		if input.Assignee != "" {
			var valid bool
			if !validUsername.MatchString(input.Assignee) {
				http.Error(w, "Ungültiges Benutzerkonto.", 400)
				return
			}
			if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM accounts WHERE admin AND username=$1)", input.Assignee).Scan(&valid); err != nil {
				fail(w, err)
				return
			}
			if !valid {
				http.Error(w, "Bitte einen Administrator auswählen.", 400)
				return
			}
		}
		assignee = input.Assignee
		_, err = tx.ExecContext(ctx, "UPDATE alert_states SET assignee=$2 WHERE incident_id=$1", id, assignee)
	case "comment":
	default:
		http.Error(w, "Unbekannte Alarmaktion.", 400)
		return
	}
	if err == nil {
		_, err = tx.ExecContext(ctx, `INSERT INTO incident_notes(incident_id,author,action,comment,assignee) VALUES($1,$2,$3,$4,$5)`, id, actor, input.Action, input.Comment, assignee)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(204)
}
