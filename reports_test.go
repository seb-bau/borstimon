package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"time"
)

func TestAvailabilitySpans(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(schema)
	d.exec(`INSERT INTO devices(name,address,group_name) VALUES('Router','r.test','LAN'),('Linux','l.test','Server');
 INSERT INTO ping_sensors(device_id,interval_s) VALUES(1,60),(2,30);
 INSERT INTO snmp_sensors(device_id,kind,label,target,interval_s) VALUES
 (1,'traffic','Port','1',60),(2,'ssh_service','Dienst','sshd',60),(2,'content','Website','https://l.test',60);
 INSERT INTO alert_windows(scope,title,starts,ends) VALUES('g:LAN','Update','2024-01-01 10:03Z','2024-01-01 10:04Z');
 INSERT INTO ping_samples(sensor_id,measured_at,loss,problem)
 SELECT 1,'2024-01-01 10:00Z'::timestamptz+i*interval '1 minute',loss,'' FROM (VALUES(0,0),(1,100),(2,100),(3,100),(5,30)) v(i,loss) ORDER BY i;
 INSERT INTO snmp_samples(sensor_id,measured_at,status,problem) VALUES
 (1,'2024-01-01 10:01Z',2,''),(2,'2024-01-01 10:03Z',3,''),(3,'2024-01-01 10:02Z',NULL,'Zeitüberschreitung')`)
	d.count("availability_spans WHERE source=-1", 4)
	d.drain(pingStore, 0, 2)
	d.count("ping_samples", 0)
	s := sensorEngine{db: d.db}
	start := time.Date(2024, 1, 1, 10, 0, 30, 0, time.UTC)
	p := reportPeriod{start, start.Add(5 * time.Minute), "s:-1", 40}
	r, err := s.buildReport(context.Background(), p)
	if err != nil || len(r.Rows) != 1 {
		t.Fatal(err, r)
	}
	row := r.Rows[0]
	if row.Up != 60 || row.Down != 120 || row.Maintenance != 60 || row.Unknown != 60 || row.Count != 1 || row.Longest != 120 || row.Status != "Verfehlt" || row.Budget != 108 || row.coverage() != 75 || row.LastStart == nil || row.LastEnd.Sub(*row.LastStart) != 2*time.Minute {
		t.Fatalf("%+v", row)
	}
	p.Scope = "*"
	r, err = s.buildReport(context.Background(), p)
	if err != nil || r.Empty != 1 || r.Missed != 4 || r.Total.Down != 300 || r.Total.Count != 4 || r.Rows[4].Rate != nil {
		t.Fatal(r, err)
	}
	p.Scope = "g:LAN"
	r, err = s.buildReport(context.Background(), p)
	if err != nil || len(r.Rows) != 2 || r.Total.Down != 180 {
		t.Fatal(r, err)
	}
	d.exec("DELETE FROM devices WHERE id=1")
	d.count("availability_spans WHERE source IN (-1,1)", 0)
}

func TestReportAPI(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(`INSERT INTO devices(name,address,group_name) VALUES('=Test','r.test','Büro');
 INSERT INTO ping_sensors(device_id,interval_s) VALUES(1,60)`)
	date := time.Now().In(reportZone).AddDate(0, 0, -1).Format(time.DateOnly)
	path := "reports?from=" + date + "&through=" + date + "&scope=*&target=99.9"
	const login = `{"username":"view","password":"test-password-view"}`
	apiTest(t, d.app, d.admin, "POST", "users", login, 204)
	viewer := apiTest(t, d.app, nil, "POST", "session", login, 200).Result().Cookies()[0]
	apiTest(t, d.app, viewer, "GET", "reports/plan", "", 403)
	apiTest(t, d.app, viewer, "PUT", "reports/plan", "{}", 403)
	apiTest(t, d.app, nil, "GET", path, "", 401)
	data := apiTest(t, d.app, viewer, "GET", path, "", 200)
	var r slaReport
	if err := json.Unmarshal(data.Body.Bytes(), &r); err != nil || r.Empty != 1 || r.Total.Rate != nil {
		t.Fatal(err, data.Body.String())
	}
	apiTest(t, d.app, viewer, "GET", path+"&until="+r.End.UTC().Format(time.RFC3339), "", 200)
	for _, bad := range []string{"NaN", "0", "100.001", "1.0001"} {
		apiTest(t, d.app, d.admin, "GET", strings.Replace(path, "99.9", bad, 1), "", 400)
	}
	apiTest(t, d.app, d.admin, "GET", path+"&format=xml", "", 400)
	apiTest(t, d.app, d.admin, "GET", strings.Replace(path, "scope=*", "scope=s:-8", 1), "", 400)
	output := apiTest(t, d.app, viewer, "GET", path+"&format=csv", "", 200)
	reader := csv.NewReader(output.Body)
	reader.Comma = ';'
	parts, err := reader.ReadAll()
	if err != nil || len(parts) != 2 || parts[1][3] != "'=Test" || parts[1][6] != "" || parts[1][8] != "Keine Daten" {
		t.Fatal(err, parts)
	}
	pdf := apiTest(t, d.app, viewer, "GET", path+"&format=pdf", "", 200)
	if !bytes.HasPrefix(pdf.Body.Bytes(), []byte("%PDF-1.4")) || pdf.Header().Get("Content-Type") != "application/pdf" {
		t.Fatal(pdf.Header())
	}
	if value := pdfLiteral("A(B)\\\n"); value != `A\(B\)\\?` {
		t.Fatalf("%q", value)
	}
}

func TestSLADates(t *testing.T) {
	now := time.Date(2027, 11, 1, 8, 0, 0, 0, reportZone)
	for date, want := range map[string]int{"2027-03-28": 23, "2027-10-31": 25} {
		start, end, ok := reportDates(date, date, now)
		if !ok || end.Sub(start) != time.Duration(want)*time.Hour {
			t.Fatal(start, end)
		}
	}
	if _, _, ok := reportDates("2026-01-01", "2027-01-02", now); ok {
		t.Fatal("Zeitraum zu lang")
	}
	for cadence, days := range map[string]int{"daily": 1, "weekly": 7, "monthly": 31} {
		p := reportPlan{Cadence: cadence, Hour: 8}
		period, next := p.dates(now)
		if period.Start.Day() != 32-days || period.End.Day() != 1 || period.Start.Month() != 10 || period.End.Month() != 11 || period.End.Hour() != 0 || !next.After(now) {
			t.Fatal(cadence, period, next)
		}
		_, before := p.dates(now.Add(-time.Minute))
		if !before.Equal(now) {
			t.Fatal(before)
		}
	}
	a := availability{Up: 999, Down: 1}
	a.evaluate(1000, 99.9)
	if a.Status != "Erreicht" {
		t.Fatal(a)
	}
}

func TestReportDelivery(t *testing.T) {
	d := newDeviceTest(t)
	s := sensorEngine{db: d.db}
	const plan = `{"enabled":true,"cadence":"weekly","scope":"*","target":99.9,"hour":8,"recipients":"ops@example.test"}`
	put := func(body string, status int) {
		t.Helper()
		apiTest(t, d.app, d.admin, "PUT", "reports/plan", body, status)
	}
	put(plan, 400)
	d.exec(`UPDATE alert_mail SET config='{"Enabled":true,"From":"alarm@example.test","Recipients":"default@example.test","Host":"mail.test","Mode":"tls","Port":465}';
 INSERT INTO devices(name,address,group_name) SELECT 'Switch '||i,'r.test','Büro' FROM generate_series(1,17) i;
 INSERT INTO ping_sensors(device_id,interval_s) SELECT id,60 FROM devices`)
	put(strings.Replace(plan, "ops@example.test", "invalid", 1), 400)
	put(strings.Replace(plan, "weekly", "never", 1), 400)
	put(plan, 204)
	apiTest(t, d.app, d.admin, "GET", "reports/plan", "", 200)
	d.exec("UPDATE report_plan SET next_run=now()-interval '1 minute'")
	var calls int
	now := time.Now().Add(time.Minute)
	send := func(ctx context.Context, c mailSettings, to, body string) error {
		calls++
		if calls == 1 {
			return errors.New("SMTP nicht erreichbar")
		}
		if to != "ops@example.test" || strings.Contains(body, to) {
			t.Fatal(to)
		}
		msg, err := mail.ReadMessage(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
		if err != nil {
			t.Fatal(err)
		}
		parts := multipart.NewReader(msg.Body, params["boundary"])
		for i, typ := range []string{"text/plain", "application/pdf", "text/csv"} {
			part, err := parts.NextPart()
			if err != nil || !strings.HasPrefix(part.Header.Get("Content-Type"), typ) {
				t.Fatal(typ, err)
			}
			data, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
			if err != nil || len(data) == 0 || i == 1 && !bytes.Contains(data, []byte("/Count 2")) || i == 2 && !bytes.Contains(data, []byte("Switch 17")) {
				t.Fatal(typ, err)
			}
		}
		return nil
	}
	for _, offset := range []int{0, 1, 16, 17} {
		if err := s.sendReport(context.Background(), now.Add(time.Duration(offset)*time.Minute), send); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
	d.count("report_plan WHERE last_sent IS NOT NULL AND failure='' AND attempts=0", 1)
	put(strings.Replace(plan, "true", "false", 1), 204)
	d.count("report_plan WHERE next_run IS NULL", 1)
}

func TestReportPauseAndSchedule(t *testing.T) {
	d := newDeviceTest(t)
	d.exec(`INSERT INTO devices(name,address,group_name) VALUES('Router','r.test','LAN');
 INSERT INTO sensor_schedules(name,days,starts,ends,zone) VALUES('Büro','{1,2,3,4,5}',480,1080,'Europe/Berlin');
 INSERT INTO ping_sensors(device_id,interval_s,schedule_id) VALUES(1,300,1);
 INSERT INTO ping_samples(sensor_id,measured_at,loss,problem) VALUES
 (1,'2024-01-02 16:59:15Z',100,''),(1,'2024-01-02 17:01:00Z',0,'')`)
	d.count("availability_spans WHERE state='down' AND ends-starts=interval '45 seconds'", 1)
	d.count("availability_spans", 1)
	d.exec(`UPDATE ping_sensors SET schedule_id=NULL;
 INSERT INTO ping_samples(sensor_id,measured_at,loss,problem) VALUES(1,clock_timestamp()-interval '10 seconds',0,'');
 UPDATE ping_sensors SET paused=true`)
	d.count("availability_spans WHERE state='up' AND ends<=clock_timestamp()", 1)
}
