package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestNoticeRules(t *testing.T) {
	d := newDeviceTest(t)
	const rule = `{"Scope":"*","Metric":"status","Enabled":true,"Count":1,"Reminder":15,"Stages":[{"Minutes":5,"Recipients":"a@example.test"},{"Minutes":10,"Recipients":"b@example.test"}]}`
	for _, bad := range []string{
		strings.Replace(rule, "15", "-1", 1), strings.Replace(rule, "15", "10081", 1),
		strings.Replace(rule, "10", "5", 1), strings.Replace(rule, `"Minutes":5`, `"Minutes":0`, 1),
		strings.Replace(rule, "a@example.test", "invalid", 1), strings.Replace(rule, "a@example.test", "", 1),
		strings.Replace(rule, `"Minutes":10`, `"Minutes":10,"Channels":[999]`, 1),
	} {
		apiTest(t, d.app, d.admin, "PUT", "alerts/rules", bad, 400)
	}
	apiTest(t, d.app, d.admin, "PUT", "alerts/rules", rule, 204)
}

func TestTimedNotices(t *testing.T) {
	d := newDeviceTest(t)
	s := sensorEngine{db: d.db, key: make([]byte, 32)}
	ctx := context.Background()
	d.exec(`INSERT INTO devices(name,address,group_name) VALUES('Router','r.test','LAN');
 INSERT INTO ping_sensors(device_id,interval_s) VALUES(1,60);
 UPDATE alert_mail SET config=config || '{"Enabled":true,"Recipients":"ops@example.test"}'`)
	for _, channel := range []string{
		`{"Name":"Teams","Enabled":true,"Kind":"teams","Target":{"URL":"https://teams.test/key"}}`,
		`{"Name":"Bot","Enabled":true,"Kind":"telegram","Target":{"Chat":"-12345","Token":"1:token"}}`,
		`{"Name":"Dienst","Enabled":true,"Kind":"webhook","Target":{"URL":"https://service.test/key"}}`,
	} {
		apiTest(t, d.app, d.admin, "PUT", "alerts/channels", channel, 204)
	}
	const rule = `{"Scope":"g:LAN","Metric":"status","Enabled":true,"Count":1,"Recovery":true,"Channels":[1],"Reminder":5,"Stages":[{"Minutes":10,"Channels":[2],"Recipients":"lead@example.test"},{"Minutes":20,"Channels":[3]}]}`
	apiTest(t, d.app, d.admin, "PUT", "alerts/rules", rule, 204)
	apiTest(t, d.app, d.admin, "DELETE", "alerts/channels", `{"id":2}`, 409)
	start := time.Now().UTC().Truncate(time.Second)
	measure := func(minutes, loss int) {
		t.Helper()
		_, err := d.db.Exec(`INSERT INTO alert_inputs(ping_id,measured,value,secondary,problem) VALUES(1,$1,8,$2,CASE WHEN $2::double precision=100 THEN 'Keine Antwort' ELSE '' END)`, start.Add(time.Duration(minutes)*time.Minute), loss)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.evaluateAlerts(ctx); err != nil {
			t.Fatal(err)
		}
	}
	tick := func(minutes int) {
		t.Helper()
		if err := s.dueNotices(ctx, start.Add(time.Duration(minutes)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	measure(0, 30)
	d.count("alert_events WHERE delivery='pending' AND notice='change'", 2)
	tick(4)
	d.count("alert_events", 2)
	tick(5)
	d.exec(schema)
	tick(5)
	d.count("alert_events WHERE notice='reminder' AND stage=0", 2)
	tick(10)
	tick(10)
	d.count("alert_events WHERE notice='escalation' AND stage=1 AND channel_id=2", 1)
	d.count("alert_events WHERE notice='escalation' AND stage=1 AND recipients='lead@example.test'", 1)
	d.count("alert_events WHERE notice='reminder'", 2)
	d.exec("UPDATE ping_sensors SET paused=true")
	tick(15)
	d.count("alert_events", 6)
	d.exec("UPDATE ping_sensors SET paused=false; UPDATE alert_events SET delivery='sent' WHERE delivery='pending'")
	tick(16)
	d.count("alert_events WHERE notice='reminder' AND stage=1", 3)
	apiTest(t, d.app, d.admin, "POST", "alerts/incidents/1", `{"level":1,"action":"acknowledge"}`, 204)
	tick(25)
	d.count("alert_events WHERE delivery='pending'", 0)
	d.count("alert_states WHERE stage=1", 1)
	apiTest(t, d.app, d.admin, "POST", "alerts/incidents/1", `{"level":1,"action":"reopen"}`, 204)
	if _, err := d.db.Exec(`INSERT INTO alert_windows(scope,title,starts,ends) VALUES('g:LAN','Wartung',$1,$2)`, start, start.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	tick(26)
	d.count("alert_states WHERE stage=1", 1)
	d.exec("DELETE FROM alert_windows")
	tick(27)
	d.count("alert_events WHERE stage=2 AND channel_id=3 AND notice='escalation'", 1)
	d.exec("UPDATE alert_events SET delivery='sent' WHERE delivery='pending'")
	tick(60)
	tick(60)
	d.count("alert_events WHERE stage=2 AND notice='reminder'", 4)
	d.count("alert_events WHERE stage=2 AND notice='reminder' AND recipients='ops@example.test, lead@example.test'", 1)
	tick(65)
	d.count("alert_events WHERE stage=2 AND notice='reminder'", 4)
	measure(66, 0)
	d.count("alert_events WHERE delivery='pending' AND level>0", 0)
	d.count("alert_events WHERE delivery='pending' AND level=0", 4)
	tick(70)
	d.count("alert_states", 0)
	measure(71, 20)
	d.count("alert_states WHERE stage=0 AND acknowledged_at IS NULL", 1)
	tick(100)
	d.count("alert_events WHERE incident_id<>1 AND notice='escalation' AND stage=2", 3)
	d.count("alert_events WHERE incident_id<>1 AND notice='reminder'", 0)
	apiTest(t, d.app, d.admin, "POST", "alerts/incidents/2", `{"level":1,"action":"acknowledge"}`, 204)
	measure(101, 100)
	d.count("alert_states WHERE stage=2 AND acknowledged_at IS NULL AND level=2", 1)
	d.count("alert_events WHERE level=2 AND delivery='pending'", 4)
	apiTest(t, d.app, d.admin, "DELETE", "alerts/rules", `{"Scope":"g:LAN","Metric":"status"}`, 204)
	tick(120)
	d.count("alert_events WHERE delivery='pending'", 0)
	apiTest(t, d.app, d.admin, "DELETE", "alerts/channels", `{"id":2}`, 204)
}
