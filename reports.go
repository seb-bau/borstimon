package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

var reportZone = func() *time.Location {
	location, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		panic(err)
	}
	return location
}()

type reportPeriod struct {
	Start, End time.Time
	Scope      string
	Target     float64
}

type availability struct {
	Up, Down, Maintenance, Unknown, Budget float64
	Rate                                   *float64
	Count                                  int
	Longest                                float64
	Status                                 string
}

type reportRow struct {
	Source, Device     int64
	Group, Name, Label string
	LastStart, LastEnd *time.Time
	availability
}

type slaReport struct {
	reportPeriod
	Rows               []reportRow
	Total              availability
	Met, Missed, Empty int
}

func (a *availability) evaluate(seconds, target float64) {
	observed := a.Up + a.Down
	a.Unknown = math.Max(0, seconds-observed-a.Maintenance)
	a.Budget = observed * (100 - target) / 100
	if observed == 0 {
		a.Status = "Keine Daten"
		return
	}
	rate := 100 * a.Up / observed
	a.Rate = &rate
	if a.Down <= a.Budget+1e-7 {
		a.Status = "Erreicht"
	} else {
		a.Status = "Verfehlt"
	}
}

func (s sensorEngine) buildReport(ctx context.Context, p reportPeriod) (slaReport, error) {
	report := slaReport{reportPeriod: p, Rows: []reportRow{}}
	rows, err := s.db.QueryContext(ctx, availabilityQuery, p.Start, p.End, p.Scope)
	if err != nil {
		return report, err
	}
	defer rows.Close()
	total := &report.Total
	seconds := p.End.Sub(p.Start).Seconds()
	for rows.Next() {
		var row reportRow
		if err := rows.Scan(&row.Source, &row.Device, &row.Group, &row.Name, &row.Label, &row.Up, &row.Down, &row.Maintenance, &row.Count, &row.Longest, &row.LastStart, &row.LastEnd); err != nil {
			return report, err
		}
		row.evaluate(seconds, p.Target)
		switch row.Status {
		case "Erreicht":
			report.Met++
		case "Verfehlt":
			report.Missed++
		default:
			report.Empty++
		}
		total.Up += row.Up
		total.Down += row.Down
		total.Maintenance += row.Maintenance
		total.Count += row.Count
		total.Longest = math.Max(total.Longest, row.Longest)
		report.Rows = append(report.Rows, row)
	}
	total.evaluate(seconds*float64(len(report.Rows)), p.Target)
	sort.SliceStable(report.Rows, func(i, j int) bool {
		a, b := report.Rows[i].Rate, report.Rows[j].Rate
		return a != nil && (b == nil || *a < *b)
	})
	return report, rows.Err()
}

func validTargetRate(value float64) bool {
	return value >= 0.001 && value <= 100 && math.Abs(value*1000-math.Round(value*1000)) < 1e-8
}

func (s sensorEngine) reportScope(ctx context.Context, scope string) bool {
	if strings.HasPrefix(scope, "s:") {
		id, err := strconv.ParseInt(scope[2:], 10, 64)
		var ok bool
		return err == nil && scope == "s:"+strconv.FormatInt(id, 10) && s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ping_sensors WHERE -id=$1 UNION ALL SELECT 1 FROM snmp_sensors WHERE id=$1)`, id).Scan(&ok) == nil && ok
	}
	return s.validScope(ctx, scope)
}

func reportDates(from, through string, now time.Time) (time.Time, time.Time, bool) {
	start, err1 := time.ParseInLocation(time.DateOnly, from, reportZone)
	last, err2 := time.ParseInLocation(time.DateOnly, through, reportZone)
	end := last.AddDate(0, 0, 1)
	if err1 != nil || err2 != nil || last.Before(start) || end.After(start.AddDate(0, 0, 366)) || last.After(now) || start.Before(now.In(reportZone).AddDate(-5, 0, -1)) {
		return start, end, false
	}
	if end.After(now) {
		end = now.In(reportZone)
	}
	return start, end, end.After(start)
}

func (s sensorEngine) report(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	start, end, ok := reportDates(q.Get("from"), q.Get("through"), time.Now())
	if q.Has("until") {
		until, err := time.Parse(time.RFC3339Nano, q.Get("until"))
		if err != nil || until.After(end) || !until.After(start) || until.In(reportZone).Add(-time.Nanosecond).Format(time.DateOnly) != q.Get("through") {
			http.Error(w, "Ungültiges Berichtsende.", 400)
			return
		}
		end = until.In(reportZone)
	}
	target, err := strconv.ParseFloat(q.Get("target"), 64)
	if !ok || err != nil || !validTargetRate(target) {
		http.Error(w, "Bitte einen Zeitraum von höchstens 366 Tagen und ein SLA-Ziel zwischen 0,001 und 100 % angeben.", 400)
		return
	}
	scope := q.Get("scope")
	if !s.reportScope(r.Context(), scope) {
		http.Error(w, "Bitte Gruppe, Gerät oder Sensor prüfen.", 400)
		return
	}
	report, err := s.buildReport(r.Context(), reportPeriod{start, end, scope, target})
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	format := q.Get("format")
	switch format {
	case "":
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(report)
	case "csv", "pdf":
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="BorstiMon-%s-%s.%s"`, q.Get("from"), q.Get("through"), format))
		if format == "pdf" {
			w.Header().Set("Content-Type", "application/pdf")
			w.Write(report.pdf())
		} else {
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Write(report.csv())
		}
	default:
		http.Error(w, "Unbekanntes Berichtsformat.", 400)
	}
}

func (r slaReport) periodLabel() string {
	return r.Start.In(reportZone).Format("02.01.2006 15:04") + " – " + r.End.In(reportZone).Format("02.01.2006 15:04")
}

func decimal(value float64) string {
	return strings.Replace(strconv.FormatFloat(value, 'f', 3, 64), ".", ",", 1)
}

func (a availability) percentage() string {
	if a.Rate == nil {
		return "–"
	}
	return decimal(*a.Rate) + " %"
}

func elapsed(seconds float64) string {
	n := int64(math.Round(seconds))
	return fmt.Sprintf("%02d:%02d:%02d", n/3600, n/60%60, n%60)
}
