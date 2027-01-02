package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"time"
)

const reportPlanSchema = `
CREATE TABLE IF NOT EXISTS report_plan (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 config jsonb NOT NULL,
 next_run timestamptz,
 retry_at timestamptz,
 attempts integer NOT NULL DEFAULT 0,
 last_sent timestamptz,
 failure text NOT NULL DEFAULT '',
 revision bigint NOT NULL DEFAULT 0
);
INSERT INTO report_plan(config) VALUES('{"Enabled":false,"Cadence":"weekly","Hour":8,"Target":99.9,"Scope":"*","Recipients":""}')
 ON CONFLICT DO NOTHING;
`

type reportPlan struct {
	Enabled                    bool
	Cadence, Scope, Recipients string
	Hour                       int
	Target                     float64
}

func (p reportPlan) shift(t time.Time, step int) time.Time {
	switch p.Cadence {
	case "monthly":
		return t.AddDate(0, step, 0)
	case "weekly":
		return t.AddDate(0, 0, 7*step)
	default:
		return t.AddDate(0, 0, step)
	}
}

func (p reportPlan) dates(now time.Time) (reportPeriod, time.Time) {
	local := now.In(reportZone)
	day := local.Day()
	switch p.Cadence {
	case "monthly":
		day = 1
	case "weekly":
		day -= (int(local.Weekday()) + 6) % 7
	}
	due := time.Date(local.Year(), local.Month(), day, p.Hour, 0, 0, 0, reportZone)
	if due.After(now) {
		due = p.shift(due, -1)
	}
	end := time.Date(due.Year(), due.Month(), due.Day(), 0, 0, 0, 0, reportZone)
	return reportPeriod{p.shift(end, -1), end, p.Scope, p.Target}, p.shift(due, 1)
}

func (s sensorEngine) reportSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if r.Method == http.MethodGet {
		rowJSON(w, s.db.QueryRowContext(ctx, `SELECT json_build_object('plan',config,'next',next_run,'last',last_sent,
 'failure',failure,'retry',retry_at,'attempts',attempts,'mail',(SELECT (config->>'Enabled')::boolean FROM alert_mail))
 FROM report_plan`))
		return
	}
	var p reportPlan
	if !decode(w, r, &p) {
		return
	}
	p.Recipients = strings.TrimSpace(p.Recipients)
	if (p.Cadence != "daily" && p.Cadence != "weekly" && p.Cadence != "monthly") || p.Hour < 0 || p.Hour > 23 || p.Hour == 2 ||
		!validTargetRate(p.Target) || !s.reportScope(ctx, p.Scope) {
		http.Error(w, "Bitte Versandzeit, Auswahl und SLA-Ziel prüfen.", 400)
		return
	}
	if p.Recipients != "" {
		if _, err := mailAddresses(p.Recipients); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
	}
	var next any
	if p.Enabled {
		cfg, err := readMail(ctx, s.db)
		if err != nil {
			fail(w, err)
			return
		}
		if !cfg.Enabled || cfg.validate() != nil {
			http.Error(w, "Bitte zuerst den E-Mail-Versand unter Alarme → Benachrichtigungen einrichten und aktivieren.", 400)
			return
		}
		_, next = p.dates(time.Now())
	}
	raw, _ := json.Marshal(p)
	if _, err := s.db.ExecContext(ctx, `UPDATE report_plan SET config=$1,next_run=$2,retry_at=NULL,attempts=0,failure='',revision=revision+1`, string(raw), next); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(204)
}

func (r slaReport) message(from string, now time.Time) string {
	var msg bytes.Buffer
	writer := multipart.NewWriter(&msg)
	subject := mime.QEncoding.Encode("UTF-8", "[BorstiMon] SLA-Bericht · "+r.Start.Format("02.01.2006"))
	fmt.Fprintf(&msg, "From: %s\r\nTo: undisclosed-recipients:;\r\nDate: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=%q\r\n\r\n", from, now.Format(time.RFC1123Z), subject, writer.Boundary())
	part := func(kind, name string, data []byte) {
		header := textproto.MIMEHeader{}
		header.Set("Content-Type", kind)
		header.Set("Content-Transfer-Encoding", "base64")
		if name != "" {
			header.Set("Content-Disposition", `attachment; filename="`+name+`"`)
		}
		body, _ := writer.CreatePart(header)
		for len(data) > 0 {
			n := min(len(data), 57)
			fmt.Fprint(body, base64.StdEncoding.EncodeToString(data[:n]), "\r\n")
			data = data[n:]
		}
	}
	text := fmt.Sprintf("BorstiMon · Verfügbarkeit und SLA\r\n%s (Europe/Berlin)\r\n\r\nVerfügbarkeit: %s\r\nAusfallzeit über alle Sensoren: %s\r\nSLA-Ziel: %s %%\r\nErreicht: %d · Verfehlt: %d · Ohne Daten: %d\r\n\r\nWartung und Zeiten ohne Messwerte sind ausgenommen. Einzelwerte stehen in PDF und CSV.\r\n", r.periodLabel(), r.Total.percentage(), elapsed(r.Total.Down), decimal(r.Target), r.Met, r.Missed, r.Empty)
	part("text/plain; charset=UTF-8", "", []byte(text))
	name := "BorstiMon-" + r.Start.Format(time.DateOnly)
	part("application/pdf", name+".pdf", r.pdf())
	part("text/csv; charset=UTF-8", name+".csv", r.csv())
	writer.Close()
	return msg.String()
}

type reportDelivery func(context.Context, mailSettings, string, string) error

func (s sensorEngine) sendReport(ctx context.Context, now time.Time, deliver reportDelivery) error {
	var raw []byte
	var revision int64
	var attempts int
	err := s.db.QueryRowContext(ctx, `UPDATE report_plan SET attempts=attempts+1,retry_at=$1::timestamptz+interval '15 minutes'
 WHERE next_run<=$1 AND (retry_at IS NULL OR retry_at<=$1) AND (config->>'Enabled')::boolean
 RETURNING config,revision,attempts`, now).Scan(&raw, &revision, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var plan reportPlan
	if err = json.Unmarshal(raw, &plan); err != nil {
		return err
	}
	period, next := plan.dates(now)
	cfg, err := readMail(ctx, s.db)
	if err != nil {
		return err
	}
	recipients := plan.Recipients
	if recipients == "" {
		recipients = cfg.Recipients
	}
	failure := ""
	if !cfg.Enabled {
		failure = "E-Mail-Versand ist ausgeschaltet."
	} else {
		report, err := s.buildReport(ctx, period)
		if err != nil {
			return err
		}
		if len(report.Rows) == 0 {
			failure = "Keine Sensoren für den Bericht gefunden."
		} else if err = deliver(ctx, cfg, recipients, report.message(cfg.From, now)); err != nil {
			failure = err.Error()
		}
	}
	if failure != "" && attempts < 3 {
		_, err = s.db.ExecContext(ctx, "UPDATE report_plan SET failure=$1 WHERE revision=$2", failure, revision)
	} else {
		_, err = s.db.ExecContext(ctx, `UPDATE report_plan SET next_run=$1,attempts=0,retry_at=NULL,failure=$2,
 last_sent=CASE WHEN $2='' THEN $3 ELSE last_sent END WHERE revision=$4`, next, failure, now, revision)
	}
	return err
}

func (s sensorEngine) runReports(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var cleanup time.Time
	for {
		if time.Now().After(cleanup) {
			if _, err := s.db.ExecContext(ctx, "DELETE FROM availability_spans WHERE ends<now()-interval '5 years'"); err != nil && ctx.Err() == nil {
				log.Printf("Berichtsarchiv: %v", err)
			}
			cleanup = time.Now().Add(24 * time.Hour)
		}
		if err := s.sendReport(ctx, time.Now(), func(ctx context.Context, c mailSettings, to, body string) error {
			return s.sendMessage(ctx, c, to, body, nil)
		}); err != nil && ctx.Err() == nil {
			log.Printf("Berichtsversand: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
